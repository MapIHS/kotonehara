package handlers

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/MapIHS/kotonehara/internal/commands"
	"github.com/MapIHS/kotonehara/internal/service/api"
	"github.com/MapIHS/kotonehara/internal/service/openai"
)

// Only expose read-only operations. Never dispatch model text as a bot command.
func aiTools(group bool, prefix string) []openai.Tool {
	return []openai.Tool{
		openai.QueryTool("calculate", "Hitung satu operasi, misalnya 123.5 * 4. Operator + - * / dengan spasi.", calculate),
		openai.QueryTool("bot_help", "Cari perintah bot berdasarkan nama, tag, atau deskripsi. Gunakan * untuk daftar.", func(_ context.Context, q string) (string, error) {
			var b strings.Builder
			for _, c := range commands.Commands() {
				if c.IsOwner || c.IsAdmin || c.IsBotAdmin || c.Disable || group && c.IsPrivate || !group && c.IsGroup {
					continue
				}
				if q != "*" && !strings.Contains(strings.ToLower(c.Name+" "+c.Tags+" "+c.Description), strings.ToLower(q)) {
					continue
				}
				fmt.Fprintf(&b, "%s%s — %s\n", prefix, c.Name, c.Description)
				if b.Len() > 3700 {
					break
				}
			}
			if b.Len() == 0 {
				return "Tidak ditemukan.", nil
			}
			return b.String(), nil
		}),
	}
}

func calculate(_ context.Context, q string) (string, error) {
	f := strings.Fields(q)
	bad := errors.New("invalid calculation")
	if len(f) != 3 {
		return "", bad
	}
	a, e := strconv.ParseFloat(f[0], 64)
	b, e2 := strconv.ParseFloat(f[2], 64)
	if e != nil || e2 != nil || math.IsInf(a, 0) || math.IsInf(b, 0) {
		return "", bad
	}
	switch f[1] {
	case "+":
		a += b
	case "-":
		a -= b
	case "*":
		a *= b
	case "/":
		a /= b
	default:
		return "", bad
	}
	if math.IsNaN(a) || math.IsInf(a, 0) {
		return "", bad
	}
	return strconv.FormatFloat(a, 'g', -1, 64), nil
}

// Only forward the explicit /web query, never history, quotes or model-generated text.
func webContext(ctx context.Context, base, query string) (string, error) {
	if base == "" || query == "" || len(query) > 512 {
		return "", errors.New("invalid search")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	data, err := api.Shared(base, 12*time.Second).SearchBrave(ctx, query)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, item := range data.Results[:min(5, len(data.Results))] {
		u, err := url.Parse(item.Link)
		if err != nil || u.Host == "" || u.User != nil || len(item.Link) > 500 || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		fmt.Fprintf(&b, "%.120s\n%s\n%.350s\n", item.Title, item.Link, item.Snippet)
	}
	if b.Len() == 0 {
		return "", errors.New("no results")
	}
	return b.String(), nil
}
