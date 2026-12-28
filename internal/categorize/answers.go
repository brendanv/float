package categorize

import (
	"container/list"
	"context"
	"crypto/sha256"
	"slices"
	"strings"
	"sync"

	"github.com/brendanv/float/internal/ai"
)

// AnswerCache keeps decision model answers in memory between Suggesters, and
// drops the least recently used ones when full. Safe for concurrent use.
type AnswerCache struct {
	limit int

	mu      sync.Mutex
	entries map[answerKey]*list.Element
	recent  *list.List // of *cachedAnswer, most recently used first
}

// answerKey holds what should make float ask again when it changes: the
// transaction, the model, or the accounts on offer. The examples sent along
// change with every approval, so they are left out.
type answerKey struct {
	fid      string
	target   Target
	model    string
	accounts [sha256.Size]byte
}

type cachedAnswer struct {
	key    answerKey
	result Result
}

// NewAnswerCache returns a cache that holds at most limit answers.
func NewAnswerCache(limit int) *AnswerCache {
	return &AnswerCache{limit: limit, entries: make(map[answerKey]*list.Element), recent: list.New()}
}

func (c *AnswerCache) get(key answerKey) (Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok {
		return Result{}, false
	}
	c.recent.MoveToFront(el)
	res := el.Value.(*cachedAnswer).result
	res.Guesses = slices.Clone(res.Guesses)
	return res, true
}

// put keeps res if it is an answer. Failures and refusals may not happen again,
// so those are left to be retried.
func (c *AnswerCache) put(key answerKey, res Result) {
	if res.Err != nil || len(res.Guesses) == 0 && !res.NoneFits {
		return
	}
	res.Guesses = slices.Clone(res.Guesses)
	res.Usage = ai.DecisionUsage{} // reusing it is free

	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		el.Value.(*cachedAnswer).result = res
		c.recent.MoveToFront(el)
		return
	}
	c.entries[key] = c.recent.PushFront(&cachedAnswer{key, res})
	if c.recent.Len() > c.limit {
		oldest := c.recent.Remove(c.recent.Back()).(*cachedAnswer)
		delete(c.entries, oldest.key)
	}
}

// askModel is FromModel with all of history, reusing an earlier answer if
// s.Answers has one.
func (s *Suggester) askModel(ctx context.Context, fid string, t Target) Result {
	if s.Answers == nil {
		return s.FromModel(ctx, t, "")
	}
	key := answerKey{fid, t, s.Model, sha256.Sum256([]byte(strings.Join(s.Accounts, "\n")))}
	if res, ok := s.Answers.get(key); ok {
		return res
	}
	res := s.FromModel(ctx, t, "")
	s.Answers.put(key, res)
	return res
}
