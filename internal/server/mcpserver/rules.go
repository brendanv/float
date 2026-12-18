package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/reflect/protoreflect"

	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/gen/float/v1/floatv1connect"
)

// updateRule gives update_rule patch semantics: only the fields present in
// the tool arguments change. UpdateRule replaces every field of the rule, and
// proto3 can't tell an unset field from an empty one, so the current rule is
// read with ListRules and the fields named in the JSON arguments are overlaid
// on it. A field sent as "", 0, false, {} or null is cleared.
//
// The read and the write are separate calls, so a concurrent edit to the same
// rule in between is overwritten. That is acceptable for a single-user server.
func updateRule(c floatv1connect.LedgerServiceClient) rpc {
	return rpc{
		input: (&floatv1.UpdateRuleRequest{}).ProtoReflect().Descriptor(),
		call: func(ctx context.Context, header http.Header, args []byte) (any, error) {
			sent, err := decodeRequest[floatv1.UpdateRuleRequest](header, args)
			if err != nil {
				return nil, err
			}
			id := sent.Msg.Id
			if id == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
			}

			listReq := connect.NewRequest(&floatv1.ListRulesRequest{})
			forwardHeaders(header, listReq.Header())
			list, err := c.ListRules(ctx, listReq)
			if err != nil {
				return nil, err
			}
			var cur *floatv1.TransactionRule
			for _, r := range list.Msg.Rules {
				if r.Id == id {
					cur = r
					break
				}
			}
			if cur == nil {
				return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("rule %q not found; list_rules shows the rule ids", id))
			}

			merged := &floatv1.UpdateRuleRequest{
				Id:           id,
				Pattern:      cur.Pattern,
				Payee:        cur.Payee,
				Account:      cur.Account,
				Tags:         cur.Tags,
				Priority:     cur.Priority,
				AutoReviewed: cur.AutoReviewed,
				MatchAccount: cur.MatchAccount,
			}
			if err := overlaySentFields(args, sent.Msg.ProtoReflect(), merged.ProtoReflect()); err != nil {
				return nil, err
			}

			req := connect.NewRequest(merged)
			forwardHeaders(header, req.Header())
			resp, err := c.UpdateRule(ctx, req)
			if err != nil {
				return nil, err
			}
			return resp.Msg, nil
		},
	}
}

// overlaySentFields copies onto dst each field of src whose key appears in the
// JSON object args (by proto or JSON name, as protojson accepts both). A key
// whose value decoded to the zero value clears the field.
func overlaySentFields(args []byte, src, dst protoreflect.Message) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(args, &keys); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	fields := src.Descriptor().Fields()
	for key := range keys {
		fd := fields.ByName(protoreflect.Name(key))
		if fd == nil {
			fd = fields.ByJSONName(key)
		}
		if fd == nil {
			continue // protojson already rejected unknown fields
		}
		if src.Has(fd) {
			dst.Set(fd, src.Get(fd))
		} else {
			dst.Clear(fd)
		}
	}
	return nil
}
