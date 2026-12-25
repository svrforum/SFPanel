package logging

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
)

// RequestMessage is the message of the line every answered request leaves.
const RequestMessage = "request"

func Setup(level string, output io.Writer) {
	slog.SetDefault(slog.New(newHandler(level, output)))
}

func newHandler(level string, output io.Writer) slog.Handler {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.NewJSONHandler(output, &slog.HandlerOptions{Level: lvl})
}

// splitHandler writes everything to the panel's own log file, and to stdout
// all but the requests that went well. Stdout goes to the journal, and from
// there to the system log, which was then mostly the panel's own requests.
type splitHandler struct{ file, stdout slog.Handler }

func (h splitHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.file.Enabled(ctx, l) }

func (h splitHandler) Handle(ctx context.Context, r slog.Record) error {
	err := h.file.Handle(ctx, r.Clone())
	if r.Message == RequestMessage && r.Level < slog.LevelWarn {
		return err
	}
	return errors.Join(err, h.stdout.Handle(ctx, r))
}

func (h splitHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return splitHandler{h.file.WithAttrs(attrs), h.stdout.WithAttrs(attrs)}
}

func (h splitHandler) WithGroup(name string) slog.Handler {
	return splitHandler{h.file.WithGroup(name), h.stdout.WithGroup(name)}
}

func SetupFromConfig(logLevel, logFile string) {
	if logFile != "" {
		f, err := os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			slog.Error("failed to open log file, using stdout", "path", logFile, "error", err)
		} else {
			slog.SetDefault(slog.New(splitHandler{file: newHandler(logLevel, f), stdout: newHandler(logLevel, os.Stdout)}))
			return
		}
	}
	Setup(logLevel, os.Stdout)
}
