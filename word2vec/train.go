package word2vec

import (
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// Config holds the training parameters.
type Config struct {
	Dim      int     // vector length
	Window   int     // max distance to a context word
	Negative int     // negative samples per context word
	Sample   float64 // subsampling threshold; 0 disables it
	Alpha    float64 // starting learning rate
	Epochs   int     // passes over the corpus
	Workers  int     // goroutines; the result does not depend on it
	Seed     uint64  // same seed, same vectors

	// Tests shrink these to get many rounds from a small corpus.
	shardTokens int
	roundShards int
}

// DefaultConfig returns the word2vec.c defaults for skip-gram with negative sampling.
func DefaultConfig() Config {
	return Config{
		Dim:      100,
		Window:   5,
		Negative: 5,
		Sample:   1e-3,
		Alpha:    0.025,
		Epochs:   5,
		Workers:  runtime.GOMAXPROCS(0),
	}
}

// Model holds one trained vector per vocabulary word.
type Model struct {
	Words   []string
	Dim     int
	Vectors []float32 // Words[i] is at Vectors[i*Dim : (i+1)*Dim]
}

const (
	// Rounds stay small: shards read weights up to one round old, and large
	// rounds make frequent words drift. See the README for the measurements.
	defaultShardTokens = 100
	maxRoundShards     = 8
	wordsPerShard      = 2000

	maxNegativeTable = 10_000_000
	minAlphaFraction = 1e-4

	// Sigmoid lookup table over [-maxExp, maxExp], as in word2vec.c.
	expTableSize = 1000
	maxExp       = 6
)

var sigmoidTable = func() []float32 {
	table := make([]float32, expTableSize+1)
	for i := range table {
		e := math.Exp((float64(i)/expTableSize*2 - 1) * maxExp)
		table[i] = float32(e / (e + 1))
	}
	return table
}()

// Train learns word vectors from corpus with skip-gram and negative sampling.
// Shards train on private row copies and merge in shard order: race-free and deterministic.
func Train(corpus *Corpus, cfg Config) (*Model, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if len(corpus.tokens) == 0 || len(corpus.Words) != len(corpus.Counts) {
		return nil, fmt.Errorf("corpus is empty or inconsistent; build it with ReadCorpus")
	}
	if cfg.shardTokens == 0 {
		cfg.shardTokens = defaultShardTokens
	}
	vocab, dim := len(corpus.Words), cfg.Dim
	if cfg.roundShards == 0 {
		cfg.roundShards = max(1, min(maxRoundShards, vocab/wordsPerShard))
	}
	t := &trainer{
		cfg:      cfg,
		corpus:   corpus,
		shards:   splitShards(corpus, cfg.shardTokens),
		keep:     keepProbabilities(corpus.Counts, cfg.Sample),
		negative: negativeTable(corpus.Counts, min(maxNegativeTable, 1000*vocab)),
		input:    make([]float32, vocab*dim),
		output:   make([]float32, vocab*dim),
	}
	// Small random inputs and zero outputs, as in word2vec.c.
	initRNG := rand.NewPCG(cfg.Seed, math.MaxUint64)
	for i := range t.input {
		t.input[i] = (uniform(initRNG) - 0.5) / float32(dim)
	}

	states := make([]*shardState, min(cfg.roundShards, len(t.shards)))
	for i := range states {
		states[i] = &shardState{
			input:  newRowCache(t.input, dim, vocab),
			output: newRowCache(t.output, dim, vocab),
			neu1e:  make([]float32, dim),
		}
	}

	for epoch := range cfg.Epochs {
		for first := 0; first < len(t.shards); first += cfg.roundShards {
			round := states[:min(cfg.roundShards, len(t.shards)-first)]
			t.parallel(len(round), func(i int) {
				round[i].train(t, first+i, epoch)
			})
			// Each worker merges its own range of rows, so no two write the same row.
			t.parallel(cfg.Workers, func(w int) {
				lo, hi := w*vocab/cfg.Workers, (w+1)*vocab/cfg.Workers
				for _, state := range round {
					state.input.addDeltas(lo, hi)
					state.output.addDeltas(lo, hi)
				}
			})
		}
	}
	return &Model{Words: slices.Clone(corpus.Words), Dim: dim, Vectors: t.input}, nil
}

func (cfg Config) validate() error {
	switch {
	case cfg.Dim <= 0:
		return fmt.Errorf("dimension must be greater than 0, got %d", cfg.Dim)
	case cfg.Window <= 0:
		return fmt.Errorf("window must be greater than 0, got %d", cfg.Window)
	case cfg.Negative <= 0:
		return fmt.Errorf("negative samples must be greater than 0, got %d", cfg.Negative)
	case cfg.Sample < 0:
		return fmt.Errorf("sample must not be negative, got %v", cfg.Sample)
	case cfg.Alpha <= 0:
		return fmt.Errorf("learning rate must be greater than 0, got %v", cfg.Alpha)
	case cfg.Epochs <= 0:
		return fmt.Errorf("epochs must be greater than 0, got %d", cfg.Epochs)
	case cfg.Workers <= 0:
		return fmt.Errorf("workers must be greater than 0, got %d", cfg.Workers)
	}
	return nil
}

type trainer struct {
	cfg      Config
	corpus   *Corpus
	shards   []shard
	keep     []float64 // subsampling keep probability per word
	negative []int32   // negative sampling table
	input    []float32 // word vectors, the model output
	output   []float32 // context vectors, used only for training
}

// parallel runs fn(0) to fn(n-1) on up to cfg.Workers goroutines and waits.
func (t *trainer) parallel(n int, fn func(i int)) {
	var next atomic.Int64
	var group sync.WaitGroup
	for range min(t.cfg.Workers, n) {
		group.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				fn(i)
			}
		})
	}
	group.Wait()
}

// shard is a run of whole sentences.
type shard struct {
	firstSentence, endSentence int
}

// splitShards cuts shards of at least size tokens; the cuts depend only on the corpus.
func splitShards(corpus *Corpus, size int) []shard {
	var shards []shard
	first, start := 0, 0
	for i, end := range corpus.sentenceEnds {
		if end-start >= size || i == len(corpus.sentenceEnds)-1 {
			shards = append(shards, shard{first, i + 1})
			first, start = i+1, end
		}
	}
	return shards
}

// shardState is the private memory of one shard in a round.
type shardState struct {
	input, output *rowCache
	neu1e         []float32
	sentence      []int32
}

func (s *shardState) train(t *trainer, index, epoch int) {
	s.input.reset()
	s.output.reset()
	cfg, corpus := t.cfg, t.corpus
	rng := rand.NewPCG(cfg.Seed, uint64(epoch)<<32|uint64(index))
	totalTokens := float64(cfg.Epochs) * float64(len(corpus.tokens))

	sh := t.shards[index]
	for i := sh.firstSentence; i < sh.endSentence; i++ {
		start := 0
		if i > 0 {
			start = corpus.sentenceEnds[i-1]
		}
		// Decay by corpus position, not a shared counter, so any worker gets the same rate.
		done := float64(epoch)*float64(len(corpus.tokens)) + float64(start)
		alpha := float32(cfg.Alpha * max(minAlphaFraction, 1-done/(totalTokens+1)))

		s.sentence = subsample(s.sentence[:0], corpus.tokens[start:corpus.sentenceEnds[i]], t.keep, rng)
		for pos, word := range s.sentence {
			reduce := intN(rng, cfg.Window)
			for c := pos - cfg.Window + reduce; c <= pos+cfg.Window-reduce; c++ {
				if c == pos || c < 0 || c >= len(s.sentence) {
					continue
				}
				s.trainPair(t, s.sentence[c], word, alpha, rng)
			}
		}
	}
	s.input.toDeltas()
	s.output.toDeltas()
}

// trainPair trains context to predict word against negative samples.
func (s *shardState) trainPair(t *trainer, context, word int32, alpha float32, rng *rand.PCG) {
	// l1 stays valid below: only the output cache grows in this loop.
	l1 := s.input.row(context)
	clear(s.neu1e)
	for d := range t.cfg.Negative + 1 {
		target, label := word, float32(1)
		if d > 0 {
			target, label = t.negative[intN(rng, len(t.negative))], 0
			if target == word {
				continue
			}
		}
		l2 := s.output.row(target)
		var f float32
		for i := range l1 {
			f += l1[i] * l2[i]
		}
		var g float32
		// Range check first, so a NaN from a diverging run never indexes the table.
		switch {
		case f > -maxExp && f < maxExp:
			// 2.0 avoids integer division, which would misalign the table.
			g = (label - sigmoidTable[int((f+maxExp)*(expTableSize/(2.0*maxExp)))]) * alpha
		case f > 0:
			g = (label - 1) * alpha
		default:
			g = label * alpha
		}
		for i := range l1 {
			s.neu1e[i] += g * l2[i]
			l2[i] += g * l1[i]
		}
	}
	for i := range l1 {
		l1[i] += s.neu1e[i]
	}
}

// rowCache holds a shard's copy-on-write rows of a shared matrix.
type rowCache struct {
	shared []float32 // read-only while shards train
	dim    int
	slot   []int32   // position of each row in rows, or -1
	rows   []int32   // copied rows, in order of first use
	values []float32 // copies, then deltas after toDeltas
}

func newRowCache(shared []float32, dim, vocab int) *rowCache {
	slot := make([]int32, vocab)
	for i := range slot {
		slot[i] = -1
	}
	return &rowCache{shared: shared, dim: dim, slot: slot}
}

// row returns the shard's copy of row r. It may move earlier copies.
func (c *rowCache) row(r int32) []float32 {
	s := c.slot[r]
	if s < 0 {
		s = int32(len(c.rows))
		c.slot[r] = s
		c.rows = append(c.rows, r)
		c.values = append(c.values, c.shared[int(r)*c.dim:(int(r)+1)*c.dim]...)
	}
	return c.values[int(s)*c.dim : (int(s)+1)*c.dim]
}

// toDeltas turns the copies into changes against the shared rows.
func (c *rowCache) toDeltas() {
	for i, r := range c.rows {
		delta := c.values[i*c.dim : (i+1)*c.dim]
		for j, v := range c.shared[int(r)*c.dim : (int(r)+1)*c.dim] {
			delta[j] -= v
		}
	}
}

// addDeltas adds the deltas of rows in [lo, hi) to the shared matrix.
func (c *rowCache) addDeltas(lo, hi int) {
	for i, r := range c.rows {
		if int(r) < lo || int(r) >= hi {
			continue
		}
		shared := c.shared[int(r)*c.dim : (int(r)+1)*c.dim]
		for j, d := range c.values[i*c.dim : (i+1)*c.dim] {
			shared[j] += d
		}
	}
}

func (c *rowCache) reset() {
	for _, r := range c.rows {
		c.slot[r] = -1
	}
	c.rows, c.values = c.rows[:0], c.values[:0]
}

// keepProbabilities applies the subsampling formula of word2vec.c.
func keepProbabilities(counts []int64, sample float64) []float64 {
	var total float64
	for _, c := range counts {
		total += float64(c)
	}
	keep := make([]float64, len(counts))
	for i, c := range counts {
		keep[i] = 1
		if sample > 0 {
			threshold := sample * total
			keep[i] = min(1, (math.Sqrt(float64(c)/threshold)+1)*threshold/float64(c))
		}
	}
	return keep
}

// subsample appends to dst the words of sentence that survive subsampling.
func subsample(dst, sentence []int32, keep []float64, rng *rand.PCG) []int32 {
	for _, word := range sentence {
		if p := keep[word]; p < 1 && p < uniform64(rng) {
			continue
		}
		dst = append(dst, word)
	}
	return dst
}

// negativeTable repeats each word in proportion to count^0.75.
func negativeTable(counts []int64, size int) []int32 {
	var total float64
	for _, c := range counts {
		total += math.Pow(float64(c), 0.75)
	}
	table := make([]int32, size)
	word, cumulative := 0, math.Pow(float64(counts[0]), 0.75)/total
	for i := range table {
		table[i] = int32(word)
		if float64(i+1)/float64(size) > cumulative && word < len(counts)-1 {
			word++
			cumulative += math.Pow(float64(counts[word]), 0.75) / total
		}
	}
	return table
}

func uniform64(rng *rand.PCG) float64 {
	return float64(rng.Uint64()>>11) / (1 << 53)
}

func uniform(rng *rand.PCG) float32 {
	return float32(uniform64(rng))
}

// intN maps a random number to [0, n) without a division; the bias is negligible.
func intN(rng *rand.PCG, n int) int {
	return int((rng.Uint64() >> 32) * uint64(n) >> 32)
}
