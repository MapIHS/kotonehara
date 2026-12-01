package handlers

import (
	"context"
	"reflect"
	"testing"
)

func TestReasonMentionJIDsFallBackToChatAddressing(t *testing.T) {
	reason := "lagi sama @74548267450581 dan @628123456789"
	got := reasonMentionJIDs(context.Background(), nil, reason, true)
	want := []string{"74548267450581@lid", "628123456789@lid"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lid chat = %v, want %v", got, want)
	}

	got = reasonMentionJIDs(context.Background(), nil, reason, false)
	want = []string{"74548267450581@s.whatsapp.net", "628123456789@s.whatsapp.net"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("pn chat = %v, want %v", got, want)
	}

	if got := reasonMentionJIDs(context.Background(), nil, "Tanpa alasan", true); len(got) != 0 {
		t.Fatalf("plain reason mentions = %v", got)
	}
}
