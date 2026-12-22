package ledger

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/notify"
	"github.com/brendanv/float/internal/slogctx"
)

// NotificationsConfig returns the current notification settings.
func (h *Handler) NotificationsConfig() config.NotificationsConfig {
	if cfg := h.loadCfg(); cfg != nil {
		return cfg.Notifications
	}
	return config.NotificationsConfig{}
}

// GetNotificationConfig returns the ntfy settings. The access token itself is
// never returned.
func (h *Handler) GetNotificationConfig(ctx context.Context, req *connect.Request[floatv1.GetNotificationConfigRequest]) (*connect.Response[floatv1.GetNotificationConfigResponse], error) {
	if h.loadCfg() == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("server has no config loaded"))
	}
	cfg := h.NotificationsConfig()
	return connect.NewResponse(&floatv1.GetNotificationConfigResponse{
		ServerUrl:             notify.ServerURL(cfg),
		Topic:                 cfg.Topic,
		AccessTokenConfigured: cfg.AccessToken != "",
		Priority:              int32(cfg.Priority),
		IncludeDetails:        cfg.IncludeDetails,
		IncludeRequestErrors:  cfg.IncludeRequestErrors,
	}), nil
}

// UpdateNotificationConfig replaces the ntfy settings in config.toml.
func (h *Handler) UpdateNotificationConfig(ctx context.Context, req *connect.Request[floatv1.UpdateNotificationConfigRequest]) (*connect.Response[floatv1.UpdateNotificationConfigResponse], error) {
	if h.loadCfg() == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("server has no config loaded"))
	}
	if h.configPath == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("server config path not set"))
	}

	next := config.NotificationsConfig{
		ServerURL:            strings.TrimRight(strings.TrimSpace(req.Msg.ServerUrl), "/"),
		Topic:                strings.TrimSpace(req.Msg.Topic),
		AccessToken:          strings.TrimSpace(req.Msg.GetAccessToken()),
		Priority:             int(req.Msg.Priority),
		IncludeDetails:       req.Msg.IncludeDetails,
		IncludeRequestErrors: req.Msg.IncludeRequestErrors,
	}
	if next.ServerURL == notify.DefaultServerURL {
		next.ServerURL = ""
	}
	if err := notify.Validate(next); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	err := h.lock.DoConfigPublish(ctx, "update notification settings", []string{h.configPath}, func() (func(), error) {
		newCfg := *h.loadCfg()
		// A kept token belongs to the server it was entered for, so it is
		// not carried over to a different one.
		if req.Msg.AccessToken == nil && next.ServerURL == newCfg.Notifications.ServerURL {
			next.AccessToken = newCfg.Notifications.AccessToken
		}
		newCfg.Notifications = next
		return h.saveCfg(&newCfg)
	})
	if err != nil {
		return nil, rpcErr(ctx, err, "update notification settings failed")
	}

	slogctx.FromContext(ctx).InfoContext(ctx, "updated notification settings", "enabled", next.Topic != "")
	return connect.NewResponse(&floatv1.UpdateNotificationConfigResponse{}), nil
}

// SendTestNotification publishes a test message with the saved settings.
func (h *Handler) SendTestNotification(ctx context.Context, req *connect.Request[floatv1.SendTestNotificationRequest]) (*connect.Response[floatv1.SendTestNotificationResponse], error) {
	cfg := h.NotificationsConfig()
	if cfg.Topic == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("no ntfy topic configured"))
	}
	if err := notify.Send(ctx, cfg, notify.Message{
		Title: "float: test notification",
		Body:  "Error notifications are set up.",
	}); err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	return connect.NewResponse(&floatv1.SendTestNotificationResponse{}), nil
}
