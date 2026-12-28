package ledger

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/categorize"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/rules"
	"github.com/brendanv/float/internal/slogctx"
	"golang.org/x/sync/errgroup"
)

const (
	maxSuggestFIDs        = 25
	maxCategoryCandidates = 9 // one per number key in the web UI
	maxModelAnswers       = 1000
	suggestConcurrency    = 4
	// defaultSuggestTimeout bounds the model call for one transaction. Answers
	// normally take well under a second, and the AI client waits a full minute.
	defaultSuggestTimeout = 10 * time.Second
)

// SuggestCategories ranks likely category accounts for each requested
// transaction. A transaction that can't be answered says why in its own entry;
// only a bad request or unreadable ledger data fails the call.
func (h *Handler) SuggestCategories(ctx context.Context, req *connect.Request[floatv1.SuggestCategoriesRequest]) (*connect.Response[floatv1.SuggestCategoriesResponse], error) {
	fids := req.Msg.Fids
	if len(fids) == 0 || len(fids) > maxSuggestFIDs {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("between 1 and %d fids are required, got %d", maxSuggestFIDs, len(fids)))
	}
	byFID := make(map[string]*floatv1.CategorySuggestions, len(fids))
	for _, fid := range fids {
		if fid == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fids must not be empty"))
		}
		byFID[fid] = &floatv1.CategorySuggestions{Fid: fid, Unavailable: "transaction not found"}
	}

	txns, err := cachedTransactions(ctx, h.cache, h.hl, nil)
	if err != nil {
		return nil, suggestErr(ctx, fmt.Errorf("fetch transactions: %w", err))
	}
	suggester, err := h.categorySuggester(ctx)
	if err != nil {
		return nil, suggestErr(ctx, err)
	}

	var g errgroup.Group
	g.SetLimit(suggestConcurrency)
	started := make(map[string]bool, len(byFID))
	for _, txn := range txns {
		out := byFID[txn.FID]
		if out == nil || started[txn.FID] {
			continue
		}
		started[txn.FID] = true
		g.Go(func() error {
			h.suggestCategory(ctx, suggester, txn, out)
			return nil // a failure is reported in the transaction's own entry
		})
	}
	_ = g.Wait()
	// Cancelling fails every open model call, which says nothing about the model.
	if err := ctx.Err(); err != nil {
		return nil, suggestErr(ctx, err)
	}

	resp := &floatv1.SuggestCategoriesResponse{}
	for _, fid := range fids {
		resp.Suggestions = append(resp.Suggestions, byFID[fid])
	}
	return connect.NewResponse(resp), nil
}

// categorySuggester builds a Suggester from the current rules, accounts and
// reviewed transactions. It has a model only when an API key and a decision
// model are both configured.
func (h *Handler) categorySuggester(ctx context.Context) (*categorize.Suggester, error) {
	rulesList, err := rules.Load(h.dataDir)
	if err != nil {
		return nil, fmt.Errorf("load rules: %w", err)
	}
	history, err := cachedHistory(ctx, h.cache, h.hl)
	if err != nil {
		return nil, fmt.Errorf("index reviewed transactions: %w", err)
	}
	accounts, err := cachedAccounts(ctx, h.cache, h.hl)
	if err != nil {
		return nil, fmt.Errorf("fetch accounts: %w", err)
	}
	closed, err := cachedClosedAccounts(ctx, h.cache, h.hl)
	if err != nil {
		return nil, fmt.Errorf("fetch closed accounts: %w", err)
	}

	s := &categorize.Suggester{
		Rules:    rulesList,
		History:  history,
		Accounts: categorize.CategoryAccounts(accounts, closed),
		Closed:   closed,
		Answers:  h.modelAnswers,
	}
	if cfg := h.loadCfg(); cfg != nil && cfg.AI.DecisionModel != "" {
		// Without a key there is no client. Assigning the nil one would make
		// Decider a non-nil interface.
		if client, err := h.aiClient(); err == nil {
			s.Decider, s.Model = client, cfg.AI.DecisionModel
		}
	}
	return s, nil
}

// suggestCategory fills in out with the suggestions for txn.
func (h *Handler) suggestCategory(ctx context.Context, s *categorize.Suggester, txn hledger.Transaction, out *floatv1.CategorySuggestions) {
	modelCtx, cancel := context.WithTimeout(ctx, h.suggestTimeout)
	defer cancel()
	res := s.Suggest(modelCtx, txn)
	if res.Err != nil && ctx.Err() == nil {
		slogctx.FromContext(ctx).WarnContext(ctx, "decision model failed", "fid", txn.FID, "error", res.Err)
	}

	for _, g := range res.Guesses[:min(len(res.Guesses), maxCategoryCandidates)] {
		out.Candidates = append(out.Candidates, &floatv1.CategoryCandidate{
			Account:      g.Account,
			Source:       toProtoSuggestionSource(g.Source),
			Probability:  g.Probability,
			RuleId:       g.RuleID,
			HistoryCount: int32(g.HistoryCount),
		})
	}
	out.Confident = res.Confident()
	out.Unavailable = ""
	if len(out.Candidates) == 0 {
		out.Unavailable = res.Reason
	}
}

func toProtoSuggestionSource(s categorize.Source) floatv1.SuggestionSource {
	switch s {
	case categorize.SourceRule:
		return floatv1.SuggestionSource_SUGGESTION_SOURCE_RULE
	case categorize.SourceHistory:
		return floatv1.SuggestionSource_SUGGESTION_SOURCE_HISTORY
	case categorize.SourceModel:
		return floatv1.SuggestionSource_SUGGESTION_SOURCE_MODEL
	}
	return floatv1.SuggestionSource_SUGGESTION_SOURCE_UNSPECIFIED
}

// suggestErr reports the request's own cancellation or deadline as such, and
// anything else as an internal error.
func suggestErr(ctx context.Context, err error) error {
	switch ctxErr := ctx.Err(); {
	case errors.Is(ctxErr, context.Canceled):
		return connect.NewError(connect.CodeCanceled, ctxErr)
	case ctxErr != nil:
		return connect.NewError(connect.CodeDeadlineExceeded, ctxErr)
	}
	return rpcErr(ctx, err, "suggest categories failed")
}
