package word2vec

import (
	"bytes"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/gutsimoes/faro/core"
	"github.com/gutsimoes/faro/dataset"
)

func TestTrainRejectsInvalidConfig(t *testing.T) {
	corpus, err := ReadCorpus(strings.NewReader("a b a b"), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*Config)
	}{
		{"dim", func(c *Config) { c.Dim = 0 }},
		{"window", func(c *Config) { c.Window = 0 }},
		{"negative", func(c *Config) { c.Negative = 0 }},
		{"sample", func(c *Config) { c.Sample = -1 }},
		{"alpha", func(c *Config) { c.Alpha = 0 }},
		{"epochs", func(c *Config) { c.Epochs = 0 }},
		{"workers", func(c *Config) { c.Workers = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := DefaultConfig()
			tc.change(&cfg)
			if model, err := Train(corpus, cfg); err == nil || model != nil {
				t.Errorf("got %v, %v; want nil model and an error", model, err)
			}
		})
	}
}

func TestTrainRejectsEmptyCorpus(t *testing.T) {
	if model, err := Train(&Corpus{}, DefaultConfig()); err == nil || model != nil {
		t.Errorf("got %v, %v; want nil model and an error", model, err)
	}
}

func TestKeepProbabilities(t *testing.T) {
	counts := []int64{9000, 900, 90, 10}
	keep := keepProbabilities(counts, 1e-2)
	// (sqrt(count/(sample*total)) + 1) * sample*total/count, with total 10000.
	if want := (math.Sqrt(90) + 1) * 100 / 9000; math.Abs(keep[0]-want) > 1e-12 {
		t.Errorf("keep[0] = %v, want %v", keep[0], want)
	}
	if keep[0] >= keep[1] || keep[1] >= 1 {
		t.Errorf("keep = %v, want frequent words kept less often", keep)
	}
	if keep[3] != 1 {
		t.Errorf("keep for a rare word = %v, want 1", keep[3])
	}
	for _, p := range keepProbabilities(counts, 0) {
		if p != 1 {
			t.Errorf("sample 0 must keep every word, got %v", p)
		}
	}
}

func TestSubsampleIsSeeded(t *testing.T) {
	keep := []float64{0.5, 1}
	sentence := make([]int32, 1000)
	for i := range sentence {
		sentence[i] = int32(i % 2)
	}
	run := func(seed uint64) []int32 {
		return subsample(nil, sentence, keep, rand.NewPCG(seed, 0))
	}

	first := run(1)
	if !slices.Equal(first, run(1)) {
		t.Error("same seed gave different subsamples")
	}
	if slices.Equal(first, run(2)) {
		t.Error("different seeds gave the same subsample")
	}
	var kept [2]int
	for _, id := range first {
		kept[id]++
	}
	if kept[1] != 500 || kept[0] < 200 || kept[0] > 300 {
		t.Errorf("kept %v of 500 each, want all of word 1 and about half of word 0", kept)
	}
}

func TestNegativeTable(t *testing.T) {
	counts := []int64{1000, 100, 10}
	table := negativeTable(counts, 100000)
	var got [3]float64
	for _, id := range table {
		got[id]++
	}
	var total float64
	for _, c := range counts {
		total += math.Pow(float64(c), 0.75)
	}
	for i, c := range counts {
		want := math.Pow(float64(c), 0.75) / total
		if share := got[i] / float64(len(table)); math.Abs(share-want) > 1e-3 {
			t.Errorf("word %d: share %.4f, want %.4f", i, share, want)
		}
	}
}

func TestTrainIsDeterministic(t *testing.T) {
	corpus := topicCorpus(t, 3000)
	cfg := testConfig()
	// Many rounds, a partial last round and more workers than shards per round.
	cfg.shardTokens, cfg.roundShards = 700, 3

	train := func(workers int, seed uint64) *Model {
		cfg := cfg
		cfg.Workers, cfg.Seed = workers, seed
		model, err := Train(corpus, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return model
	}

	want := train(1, 7)
	for _, workers := range []int{1, 2, 3, 8} {
		if got := train(workers, 7); !sameBits(got.Vectors, want.Vectors) {
			t.Errorf("workers=%d: vectors differ from workers=1", workers)
		}
	}
	if sameBits(train(2, 8).Vectors, want.Vectors) {
		t.Error("different seeds gave identical vectors")
	}
}

func TestTrainGroupsWordsByContext(t *testing.T) {
	corpus := topicCorpus(t, 3000)
	for _, tc := range []struct {
		name                     string
		shardTokens, roundShards int
	}{
		// The defaults give one shard per round here; the others exercise the merge.
		{"defaults", 0, 0},
		{"2 shards per round", 100, 2},
		{"8 shards per round", 100, 8},
		{"8 small shards", 25, 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig()
			cfg.shardTokens, cfg.roundShards = tc.shardTokens, tc.roundShards
			model, err := Train(corpus, cfg)
			if err != nil {
				t.Fatal(err)
			}
			checkTopics(t, model)
		})
	}
}

func checkTopics(t *testing.T, model *Model) {
	t.Helper()
	c, err := core.NewCollection(model.Dim)
	if err != nil {
		t.Fatal(err)
	}
	for i, word := range model.Words {
		if err := c.Insert(word, model.Vectors[i*model.Dim:(i+1)*model.Dim]); err != nil {
			t.Fatal(err)
		}
	}
	similarity := func(a, b string) float64 {
		va, _ := c.Get(a)
		vb, _ := c.Get(b)
		return 1 - float64(core.CosineDistance(va, vb))
	}

	var sums [2]float64 // indexed by whether the two words share a topic
	var pairs [2]int
	for i, topic := range topics {
		for j, other := range topics {
			for _, a := range topic.items {
				for _, b := range other.items {
					if a == b {
						continue
					}
					sameTopic := 0
					if i == j {
						sameTopic = 1
					}
					sums[sameTopic] += similarity(a, b)
					pairs[sameTopic]++
				}
			}
		}
	}
	same, different := sums[1]/float64(pairs[1]), sums[0]/float64(pairs[0])
	if same-different < 0.3 {
		t.Errorf("mean similarity: same topic %.3f, different topics %.3f; want a gap of at least 0.3", same, different)
	}
}

func TestWriteTextRoundTrip(t *testing.T) {
	model, err := Train(topicCorpus(t, 200), testConfig())
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := model.WriteText(&buf); err != nil {
		t.Fatal(err)
	}
	c, _, err := dataset.LoadWithOptions(&buf, 0, dataset.LoadOptions{Strict: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.Len() != len(model.Words) || c.Dim() != model.Dim {
		t.Fatalf("loaded %d vectors of dim %d, want %d of dim %d", c.Len(), c.Dim(), len(model.Words), model.Dim)
	}
	for i, word := range model.Words {
		got, ok := c.Get(word)
		if !ok || !sameBits(got, model.Vectors[i*model.Dim:(i+1)*model.Dim]) {
			t.Errorf("%q did not survive the round trip", word)
		}
	}
}

// topics are two groups of words that share no context words.
var topics = []struct{ items, context []string }{
	{[]string{"cat", "dog", "horse", "cow"}, []string{"pet", "fur", "tail", "farm", "eats"}},
	{[]string{"car", "truck", "bus", "train"}, []string{"road", "wheel", "engine", "fuel", "drives"}},
}

// topicCorpus returns sentences that each mix one topic's items and context words.
func topicCorpus(t *testing.T, sentences int) *Corpus {
	t.Helper()
	rng := rand.New(rand.NewPCG(42, 0))
	var text strings.Builder
	for range sentences {
		topic := topics[rng.IntN(len(topics))]
		for range 8 {
			words := topic.context
			if rng.IntN(2) == 0 {
				words = topic.items
			}
			text.WriteString(words[rng.IntN(len(words))])
			text.WriteByte(' ')
		}
		text.WriteByte('\n')
	}
	corpus, err := ReadCorpus(strings.NewReader(text.String()), 1)
	if err != nil {
		t.Fatal(err)
	}
	return corpus
}

func testConfig() Config {
	cfg := DefaultConfig()
	cfg.Dim, cfg.Window, cfg.Sample, cfg.Epochs, cfg.Workers, cfg.Seed = 16, 3, 0, 3, 2, 1
	return cfg
}

func sameBits(a, b []float32) bool {
	return slices.EqualFunc(a, b, func(x, y float32) bool {
		return math.Float32bits(x) == math.Float32bits(y)
	})
}
