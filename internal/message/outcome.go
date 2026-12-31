package message

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strings"

	"github.com/MapIHS/kotonehara/internal/service/httpclient"
	"github.com/MapIHS/kotonehara/internal/textutil"
	"go.mau.fi/whatsmeow"
)

// maxReasonBytes keeps one outcome on one readable log line.
const maxReasonBytes = 120

// Reason says in the log why a command failed. Only text written in the source
// converts to it implicitly, so what a user typed cannot end up in the log;
// never convert a variable to Reason.
type Reason string

// HTTPStatus is an error for an answer with an unexpected status.
type HTTPStatus int

func (s HTTPStatus) Error() string     { return fmt.Sprintf("HTTP %d", int(s)) }
func (s HTTPStatus) LogReason() string { return s.Error() }

// Fail answers with text and marks the command as failed. cause may be nil;
// the log shows only what kind of error it is.
func (m *Message) Fail(ctx context.Context, text Reason, cause error) {
	m.FailText(ctx, text, string(text), cause)
}

// FailDetail is Fail for errors the user should read: the answer is
// "text: cause".
func (m *Message) FailDetail(ctx context.Context, text Reason, cause error) {
	m.FailText(ctx, text, fmt.Sprintf("%s: %v", text, cause), cause)
}

// FailText is Fail for an answer that is not fixed text; reason is logged in
// its place.
func (m *Message) FailText(ctx context.Context, reason Reason, text string, cause error) {
	m.Failed(reason, cause)
	_, _ = m.Reply(ctx, text)
}

// Failed marks the command as failed without answering. The first reason is
// kept: later ones are usually its consequences.
func (m *Message) Failed(reason Reason, cause error) {
	line, _, _ := strings.Cut(string(reason), "\n")
	line = textutil.Truncate(strings.TrimRight(line, " .:"), maxReasonBytes, "…")
	if kind := causeOf(cause); kind != "" {
		line += " (" + kind + ")"
	}
	m.failureMu.Lock()
	defer m.failureMu.Unlock()
	if m.failure == "" {
		m.failure, m.serverFailed = line, serverFault(cause)
	}
}

// ServerFailed says whether the command failed because of a server or the
// connection, and not because of what the user sent.
func (m *Message) ServerFailed() bool {
	m.failureMu.Lock()
	defer m.failureMu.Unlock()
	return m.serverFailed
}

// Failure returns why the command failed, or "" when it did not.
func (m *Message) Failure() string {
	m.failureMu.Lock()
	defer m.failureMu.Unlock()
	return m.failure
}

// causeOf names the kind of error. Error texts can hold links, tokens, and what
// the user typed, so they are never used. An error type can describe itself
// with a LogReason method that returns nothing private.
func causeOf(err error) string {
	var (
		named    interface{ LogReason() string }
		media    whatsmeow.DownloadHTTPError
		refused  *whatsmeow.IQError
		exit     *exec.ExitError
		network  net.Error
		timedOut = isAny(err, context.DeadlineExceeded, whatsmeow.ErrIQTimedOut, whatsmeow.ErrMessageTimedOut)
	)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.Canceled):
		return "dibatalkan"
	case timedOut, errors.As(err, &network) && network.Timeout():
		return "waktu habis"
	case errors.As(err, &named):
		return named.LogReason()
	case errors.As(err, &media):
		status := 0
		if media.Response != nil {
			status = media.StatusCode
		}
		return fmt.Sprintf("HTTP %d", status)
	case isAny(err, whatsmeow.ErrInvalidMediaSHA256, whatsmeow.ErrInvalidMediaEncSHA256,
		whatsmeow.ErrInvalidUnencryptedMediaSHA256, whatsmeow.ErrInvalidMediaHMAC, whatsmeow.ErrTooShortFile):
		return "isi file tidak cocok"
	case errors.As(err, &refused):
		return fmt.Sprintf("WhatsApp %d", refused.Code)
	case disconnected(err):
		return "WhatsApp terputus"
	case errors.As(err, &exit):
		return exit.ProcessState.String()
	case network != nil:
		return "jaringan"
	}
	return ""
}

// serverFault tells what ServerFailed returns for the cause of a failure. An
// error type can decide by itself with a ServerFault method.
func serverFault(err error) bool {
	var (
		own     interface{ ServerFault() bool }
		media   whatsmeow.DownloadHTTPError
		refused *whatsmeow.IQError
		network net.Error
	)
	switch {
	case errors.As(err, &own):
		return own.ServerFault()
	case errors.As(err, &media):
		return media.Response != nil && httpclient.ServerFault(media.StatusCode)
	case errors.As(err, &refused):
		return httpclient.ServerFault(refused.Code)
	}
	return disconnected(err) || isAny(err, whatsmeow.ErrIQTimedOut, whatsmeow.ErrMessageTimedOut) ||
		errors.As(err, &network) // context.DeadlineExceeded is one, too.
}

// disconnected: WhatsApp was not reachable, or went away before it answered.
func disconnected(err error) bool {
	var dropped *whatsmeow.DisconnectedError
	return errors.Is(err, whatsmeow.ErrNotConnected) || errors.As(err, &dropped)
}

func isAny(err error, targets ...error) bool {
	for _, target := range targets {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}
