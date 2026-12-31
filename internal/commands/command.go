package commands

import (
	"context"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/MapIHS/kotonehara/internal/clients"
	"github.com/MapIHS/kotonehara/internal/infra/config"
	"github.com/MapIHS/kotonehara/internal/infra/store"
	"github.com/MapIHS/kotonehara/internal/message"
)

// quotaCheck is set from cmd/bot/main.go to avoid circular imports.
// Returns (allowed, blockMessage, error).
var quotaCheck func(ctx context.Context, jid string, aliases []string) (bool, string, error)

// SetQuotaCheck sets the quota check function for command execution.
func SetQuotaCheck(fn func(ctx context.Context, jid string, aliases []string) (bool, string, error)) {
	quotaCheck = fn
}

// quotaRefund is set in the same way. It gives back the use that a command cost
// and returns whether there was one.
var quotaRefund func(ctx context.Context, jid string) (bool, error)

// SetQuotaRefund sets the function that gives quota back after a failure that
// was not the user's.
func SetQuotaRefund(fn func(ctx context.Context, jid string) (bool, error)) {
	quotaRefund = fn
}

func CommandExec(ctx context.Context, c *clients.Client, m *message.Message, cfg config.Config) {
	if ctx == nil || ctx.Err() != nil {
		return
	}

	s := strings.TrimSpace(m.Body)
	if s == "" {
		return
	}

	cfgPrefix := strings.TrimSpace(cfg.Prefix)
	msgPrefix := ""

	if cfgPrefix != "" && strings.HasPrefix(s, cfgPrefix) {
		msgPrefix = cfgPrefix
	}

	name := s
	if msgPrefix != "" {
		name = strings.TrimSpace(strings.TrimPrefix(name, msgPrefix))
	}

	parts := strings.Fields(name)
	if len(parts) == 0 {
		return
	}
	key := strings.ToLower(parts[0])

	cmd, ok := lookup(key)
	if !ok {
		return
	}

	// A command typed with the wrong prefix style is not an invocation, so it
	// must not start a cooldown or trigger the spam sticker.
	if cmd.IsPrefix && msgPrefix == "" {
		return
	}
	if !cmd.IsPrefix && msgPrefix != "" {
		return
	}

	started := false
	defer func() {
		if !started && m.Failure() != "" {
			logOutcome(userName(m), cmd.Name, m.Failure())
		}
	}()

	cooldownKeys := make([]string, 0, 4)
	for _, alias := range m.Identity.AliasStrings() {
		cooldownKeys = append(cooldownKeys, alias+"|"+cmd.Name)
	}
	if len(cooldownKeys) == 0 {
		cooldownKeys = append(cooldownKeys, m.Sender.ToNonAD().String()+"|"+cmd.Name)
	}
	if !allowCooldownAliases(cooldownKeys) {
		// Logged as rarely as the sticker is sent, so spam cannot flood the log.
		if shouldSendCooldownSticker(cooldownKeys[0]) {
			m.Failed("Perintah diulang terlalu cepat", nil)
			sendCooldownSticker(ctx, c, m)
		}
		return
	}

	// "<command> --d" shows the description instead of running the command.
	// It costs no quota and skips media/query validation, but still respects
	// chat visibility so hidden NSFW commands are not advertised.
	if IsHelpFlag(m.Query) && !cmd.OwnHelpFlag {
		nsfwEnabled := m.IsGroup && cmd.IsPrivate && store.IsNSFWEnabled(m.From.ToNonAD().String())
		if visibleIn(cmd, m.IsGroup, nsfwEnabled) {
			_, _ = m.Reply(ctx, BuildCommandHelp(cmd, cfgPrefix))
			return
		}
	}

	if cmd.IsOwner && !m.IsOwner {
		m.Failed("Khusus owner", nil)
		if data, err := loadOwnerSticker(); err == nil && len(data) > 0 {
			_, _ = c.SendSticker(ctx, m.From, data, false, false, m.ID)
		}
		return
	}
	if cmd.IsMedia && m.Media == nil && !(cmd.AllowAlbum && m.QuotedAlbumID != "") {
		m.Fail(ctx, "Media-nya dibutuhkan, yaa.", nil)
		return
	}
	if cmd.IsQuery {
		m.Query = quotedQuery(cmd, m)
	}
	if cmd.IsQuery && m.Query == "" {
		m.Fail(ctx, "Kueri-nya dibutuhkan, yaa.", nil)
		return
	}
	if cmd.IsGroup && !m.IsGroup {
		m.Fail(ctx, "Hanya untuk grup, yaa.", nil)
		return
	}
	if cmd.IsPrivate && m.IsGroup {
		if strings.Contains(strings.ToLower(cmd.Tags), "nsfw") {
			if !store.IsNSFWEnabled(m.From.ToNonAD().String()) {
				m.Fail(ctx, "Fitur NSFW dinonaktifkan di grup ini.\n\n_Admin dapat menyalakannya dengan perintah .nsfw_", nil)
				return
			}
		} else {
			m.Fail(ctx, "Hanya untuk chat pribadi, yaa.", nil)
			return
		}
	}
	if m.IsGroup && (cmd.IsAdmin || cmd.IsBotAdmin) {
		fillAdminStatus(ctx, c, m)
	}
	if m.IsGroup && cmd.IsAdmin && !m.IsAdmin {
		m.Fail(ctx, "Perintah ini untuk admin grup, yaa.", nil)
		return
	}
	if m.IsGroup && cmd.IsBotAdmin && !m.IsBotAdmin {
		m.Fail(ctx, "Tolong jadikan bot sebagai admin dulu, yaa.", nil)
		return
	}

	// Quota is charged only after every precondition passes, so a rejected
	// invocation (missing media/query, wrong chat, not admin) costs nothing.
	// Exempt: SkipQuota commands, FreeQuery queries, owner-only commands, owner
	// accounts, and the bot itself.
	charged := false
	freeQuery := cmd.FreeQuery != nil && cmd.FreeQuery(m.Query)
	if !cmd.SkipQuota && !freeQuery && !cmd.IsOwner && !m.IsOwner && !m.IsBot && quotaCheck != nil {
		allowed, blockMsg, err := quotaCheck(ctx, m.Identity.StateJID(), m.Identity.AliasStrings())
		if err != nil {
			// The checker already applied its fail-open/fail-closed policy;
			// an error here means the command must not run.
			log.Printf("quota check error: %v", err)
			m.Fail(ctx, "Sistem kuota sedang bermasalah. Coba lagi nanti, yaa.", err)
			return
		}
		if !allowed {
			m.FailText(ctx, "Kuota harian habis", blockMsg, nil)
			return
		}
		charged = true
	}

	if cmd.After != nil {
		cmd.After(ctx, c, m)
	}

	if cmd.ShowWait {
		_, _ = m.Reply(ctx, "Tunggu sebentar, yaa.")
	}

	started = true
	finished := false
	defer func() {
		if charged && (!finished || ctx.Err() != nil || m.ServerFailed() && !cmd.NoRefund) {
			refund(ctx, m.Identity.StateJID(), cmd.Name)
		}
	}()
	runWithSpinner(ctx, userName(m), cmd.Name, m.Failure, func() {
		defer func() {
			if !finished {
				m.Failed("Perintah berhenti karena panic", nil)
			}
		}()
		cmd.Exec(ctx, c, m, cfg)
		finished = true
	})
}

// refund gives the use back even when the bot is stopping and ctx has ended.
func refund(ctx context.Context, jid, commandName string) {
	if quotaRefund == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	given, err := quotaRefund(ctx, jid)
	if err != nil {
		log.Printf("quota refund: %v", err)
	} else if given {
		log.Printf("quota: one use of %s given back", commandName)
	}
}

var sendCooldownSticker = func(ctx context.Context, c *clients.Client, m *message.Message) {
	if data, err := loadSpamSticker(); err == nil && len(data) > 0 {
		_, _ = c.SendSticker(ctx, m.From, data, false, false, m.ID)
	}
}

func userName(m *message.Message) string {
	if m.PushName == "" {
		return m.Sender.User
	}
	return printable(m.PushName)
}

// printable drops control characters: the name is chosen by the user, who could
// otherwise start log lines of their own.
func printable(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
}

// logOutcome prints how a command ended; failure is empty for a success.
func logOutcome(userName, commandName, failure string) {
	color, mark := "32", "✓"
	if failure != "" {
		color, mark = "31", "✗"
		failure = ": " + failure
	}
	fmt.Printf("\r\033[K\033[1;%sm[%s]\033[0m \033[1;36m%s\033[0m use command \033[1;32m%s\033[0m%s\n", color, mark, userName, commandName, failure)
}

// LogLate records a command that is skipped because it arrived too late. The
// sender gets no answer, so the log is the only trace.
func LogLate(body, pushName string, age time.Duration, cfg config.Config) {
	if cmd, ok := invoked(body, cfg); ok {
		logOutcome(printable(pushName), cmd.Name, fmt.Sprintf("Pesan terlambat %d menit", int(age.Minutes())))
	}
}

func runWithSpinner(ctx context.Context, userName, commandName string, failure func() string, run func()) {
	spinner := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	done := make(chan struct{})
	finished := make(chan struct{})

	go func() {
		defer close(finished)
		i := 0
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()
		var ticker *time.Ticker
		var tick <-chan time.Time
		defer func() {
			if ticker != nil {
				ticker.Stop()
			}
		}()

		for {
			select {
			case <-done:
				logOutcome(userName, commandName, failure())
				return
			case <-ctx.Done():
				logOutcome(userName, commandName, "Bot berhenti sebelum perintah selesai")
				return
			case <-timer.C:
				fmt.Printf("\r\033[K\033[1;35m[%s]\033[0m \033[1;36m%s\033[0m use command \033[1;32m%s\033[0m", spinner[i%len(spinner)], userName, commandName)
				i++
				ticker = time.NewTicker(250 * time.Millisecond)
				tick = ticker.C
			case <-tick:
				fmt.Printf("\r\033[K\033[1;35m[%s]\033[0m \033[1;36m%s\033[0m use command \033[1;32m%s\033[0m", spinner[i%len(spinner)], userName, commandName)
				i++
			}
		}
	}()

	var stopOnce sync.Once
	stop := func() {
		stopOnce.Do(func() { close(done) })
		<-finished
	}
	defer stop()
	run()
}

func fillAdminStatus(ctx context.Context, c *clients.Client, m *message.Message) {
	admins, err := c.GroupAdmins(ctx, m.From)
	if err != nil || len(admins) == 0 {
		return
	}

	senderAliases := make(map[string]struct{})
	for _, alias := range m.Identity.AliasStrings() {
		senderAliases[alias] = struct{}{}
	}
	botIdentity := c.BotIdentity()
	for _, admin := range admins {
		if _, ok := senderAliases[admin]; ok {
			m.IsAdmin = true
		}
		if botIdentity.MatchesString(admin) {
			m.IsBotAdmin = true
		}
		if m.IsAdmin && m.IsBotAdmin {
			return
		}
	}
}

// qualityToken matches a bare quality option such as "720", "1080p" or "4k".
var qualityToken = regexp.MustCompile(`(?i)^(\d{3,4}p?|\d{1,2}k)$`)

// quotedQuery lets downloaders take the link from the replied-to message, so
// replying ".ig" to a chat containing a link works like ".ig <link>", and
// replying ".ytv 720" works like ".ytv <link> 720". A typed query that is
// anything other than quality options is returned unchanged.
func quotedQuery(cmd *Command, m *message.Message) string {
	if !strings.EqualFold(strings.TrimSpace(cmd.Tags), "downloader") {
		return m.Query
	}
	options := strings.Fields(m.Query)
	for _, option := range options {
		if !qualityToken.MatchString(option) {
			return m.Query
		}
	}
	link := message.FirstURL(m.QuotedText())
	if link == "" {
		return m.Query
	}
	return strings.Join(append([]string{link}, options...), " ")
}
