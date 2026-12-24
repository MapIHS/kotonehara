package store

import (
	"context"
	"testing"
)

func TestImageModelAcrossAliases(t *testing.T) {
	initTestDB(t)
	ctx := context.Background()
	const pn, lid, other = "628123456789@s.whatsapp.net", "123456789012345@lid", "628999@s.whatsapp.net"

	if got, err := ImageModel(ctx, pn, lid); got != "" || err != nil {
		t.Fatalf("before any choice: %q, %v", got, err)
	}
	// First seen under the LID only.
	if err := SetImageModel(ctx, "anime", lid); err != nil {
		t.Fatal(err)
	}
	if got, err := ImageModel(ctx, pn, lid); got != "anime" || err != nil {
		t.Fatalf("choice saved under the LID: %q, %v", got, err)
	}
	// The new choice replaces the row of every alias, so an old one cannot return.
	if err := SetImageModel(ctx, "flux", pn, pn, lid); err != nil {
		t.Fatal(err)
	}
	for _, aliases := range [][]string{{pn}, {pn, lid}, {lid, pn}} {
		if got, err := ImageModel(ctx, aliases...); got != "flux" || err != nil {
			t.Fatalf("%v: %q, %v", aliases, got, err)
		}
	}
	if got, _ := ImageModel(ctx, lid); got != "" {
		t.Fatalf("old LID row survived: %q", got)
	}
	if got, _ := ImageModel(ctx, other); got != "" {
		t.Fatalf("choice leaked to another person: %q", got)
	}
}

func TestImageModelNeedsAnIdentity(t *testing.T) {
	initTestDB(t)
	if err := SetImageModel(context.Background(), "anime", ""); err == nil {
		t.Fatal("saved a choice for nobody")
	}
	if got, err := ImageModel(context.Background(), ""); got != "" || err == nil {
		t.Fatalf("read a choice for nobody: %q, %v", got, err)
	}
}
