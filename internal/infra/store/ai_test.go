package store

import "testing"

func TestAIHistoryIsolationExpiryAndReset(t *testing.T) {
	initTestDB(t)
	ctx := t.Context()
	m := AIMemory{Preference: "short"}
	for _, q := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		m.Turns = append(m.Turns, AITurn{Question: q})
	}
	if err := SaveAI(ctx, "first", m); err != nil {
		t.Fatal(err)
	}
	other, err := LoadAI(ctx, "other")
	if err != nil || other.Preference != "" || len(other.Turns) != 0 {
		t.Fatal(other, err)
	}
	got, err := LoadAI(ctx, "first")
	if err != nil || len(got.Turns) != 6 || got.Turns[0].Question != "b" {
		t.Fatal(got, err)
	}
	db.MustExec("UPDATE ai_memory SET expires=0")
	if err := CleanAIMemory(ctx); err != nil {
		t.Fatal(err)
	}
	got, err = LoadAI(ctx, "first")
	if err != nil || len(got.Turns) != 0 || got.Preference != "short" {
		t.Fatal(got, err)
	}
	if err := SaveAI(ctx, "first", AIMemory{}); err != nil {
		t.Fatal(err)
	}
	got, err = LoadAI(ctx, "first")
	if err != nil || got.Preference != "" {
		t.Fatal(got, err)
	}
}
