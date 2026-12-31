// Package shared provides behavioral conformance tests for SessionStore adapters.
package shared

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	qoder "github.com/QoderAI/qoder-agent-sdk-go"
)

// -------------------------------------------------------------------------
// TS 适配层: shared/conformance.ts  ConformanceFactory, runSessionStoreConformance
// -------------------------------------------------------------------------
// 测试使用 SDK 的公开接口，由 Go 子测试传递 setup 失败和清理生命周期。
type ConformanceFactory func(t *testing.T) qoder.SessionStore

var mainKey = qoder.SessionKey{ProjectKey: "conformance-project", SessionID: "conformance-session"}

func entry(kind string) qoder.SessionStoreEntry {
	return qoder.SessionStoreEntry{Type: kind}
}

func canonicalize(t *testing.T, entries []qoder.SessionStoreEntry) any {
	t.Helper()
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func expectEntries(t *testing.T, actual, expected []qoder.SessionStoreEntry) {
	t.Helper()
	want, got := canonicalize(t, expected), canonicalize(t, actual)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries = %#v, want %#v", got, want)
	}
}

// RunSessionStoreConformance runs 13 checks, each with a fresh, isolated store.
func RunSessionStoreConformance(t *testing.T, makeStore ConformanceFactory) {
	t.Helper()
	test := func(name string, run func(*testing.T, context.Context, qoder.SessionStore)) {
		t.Run(name, func(t *testing.T) {
			store := makeStore(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			run(t, ctx, store)
		})
	}

	test("round-trips entries in order", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		entries := []qoder.SessionStoreEntry{
			{Type: "user", Extra: map[string]json.RawMessage{"nested": json.RawMessage(`{"list":[1,2]}`)}},
			{Type: "assistant", Extra: map[string]json.RawMessage{"value": json.RawMessage(`2`)}},
		}
		appendEntries(t, ctx, store, mainKey, entries...)
		expectEntries(t, load(t, ctx, store, mainKey), entries)
	})

	test("returns nil for unknown main and subpath keys", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		expectEntries(t, load(t, ctx, store, mainKey), nil)
		expectEntries(t, load(t, ctx, store, childKey(mainKey, "subagents/unknown")), nil)
	})

	test("preserves order across multiple appends", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		appendEntries(t, ctx, store, mainKey, entry("one"))
		appendEntries(t, ctx, store, mainKey, entry("two"), entry("three"))
		appendEntries(t, ctx, store, mainKey, entry("four"))
		expectEntries(t, load(t, ctx, store, mainKey), []qoder.SessionStoreEntry{entry("one"), entry("two"), entry("three"), entry("four")})
	})

	test("treats empty appends as a no-op", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		appendEntries(t, ctx, store, mainKey)
		expectEntries(t, load(t, ctx, store, mainKey), nil)
		appendEntries(t, ctx, store, mainKey, entry("kept"))
		appendEntries(t, ctx, store, mainKey)
		expectEntries(t, load(t, ctx, store, mainKey), []qoder.SessionStoreEntry{entry("kept")})
	})

	test("keeps the main transcript and subpaths independent", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		child := childKey(mainKey, "subagents/worker")
		appendEntries(t, ctx, store, mainKey, entry("main"))
		appendEntries(t, ctx, store, child, entry("child"))
		expectEntries(t, load(t, ctx, store, mainKey), []qoder.SessionStoreEntry{entry("main")})
		expectEntries(t, load(t, ctx, store, child), []qoder.SessionStoreEntry{entry("child")})
	})

	test("isolates projects with the same session ID", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		left := qoder.SessionKey{ProjectKey: "left", SessionID: "same"}
		right := qoder.SessionKey{ProjectKey: "right", SessionID: "same"}
		appendEntries(t, ctx, store, left, entry("left"))
		appendEntries(t, ctx, store, right, entry("right"))
		expectEntries(t, load(t, ctx, store, left), []qoder.SessionStoreEntry{entry("left")})
		expectEntries(t, load(t, ctx, store, right), []qoder.SessionStoreEntry{entry("right")})
	})

	test("lists main sessions by project with millisecond mtimes", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		appendEntries(t, ctx, store, qoder.SessionKey{ProjectKey: "listed", SessionID: "one"}, entry("a"))
		appendEntries(t, ctx, store, qoder.SessionKey{ProjectKey: "listed", SessionID: "two"}, entry("b"))
		appendEntries(t, ctx, store, qoder.SessionKey{ProjectKey: "other", SessionID: "three"}, entry("c"))
		sessions := listSessions(t, ctx, store, "listed")
		ids := make([]string, 0, len(sessions))
		for _, session := range sessions {
			ids = append(ids, session.SessionID)
			if session.Mtime <= 1_000_000_000_000 {
				t.Fatalf("mtime = %g, want a Unix millisecond timestamp", session.Mtime)
			}
		}
		slices.Sort(ids)
		if !slices.Equal(ids, []string{"one", "two"}) {
			t.Fatalf("session IDs = %v, want [one two]", ids)
		}
		if missing := listSessions(t, ctx, store, "missing"); len(missing) != 0 {
			t.Fatalf("sessions in a missing project = %v, want empty", missing)
		}
	})

	test("excludes subpath-only sessions from listings", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		key := childKey(qoder.SessionKey{ProjectKey: "subpath-only", SessionID: "child"}, "subagents/worker")
		appendEntries(t, ctx, store, key, entry("child"))
		if sessions := listSessions(t, ctx, store, key.ProjectKey); len(sessions) != 0 {
			t.Fatalf("sessions = %v, want empty", sessions)
		}
	})

	test("deletes a main transcript and tolerates missing keys", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		appendEntries(t, ctx, store, mainKey, entry("main"))
		deleteEntries(t, ctx, store, mainKey)
		expectEntries(t, load(t, ctx, store, mainKey), nil)
		deleteEntries(t, ctx, store, qoder.SessionKey{ProjectKey: "missing", SessionID: "missing"})
	})

	test("cascades main deletion only within the session", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		childA := childKey(mainKey, "subagents/a")
		childB := childKey(mainKey, "subagents/b")
		sibling := qoder.SessionKey{ProjectKey: mainKey.ProjectKey, SessionID: "sibling"}
		appendEntries(t, ctx, store, mainKey, entry("main"))
		appendEntries(t, ctx, store, childA, entry("a"))
		appendEntries(t, ctx, store, childB, entry("b"))
		appendEntries(t, ctx, store, sibling, entry("sibling"))
		deleteEntries(t, ctx, store, mainKey)
		expectEntries(t, load(t, ctx, store, mainKey), nil)
		expectEntries(t, load(t, ctx, store, childA), nil)
		expectEntries(t, load(t, ctx, store, childB), nil)
		expectEntries(t, load(t, ctx, store, sibling), []qoder.SessionStoreEntry{entry("sibling")})
		if _, ok := store.(qoder.SessionStoreSubkeyLister); ok {
			expectSubkeys(t, ctx, store, mainKey)
		}
	})

	test("deletes only the requested subpath", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		childA := childKey(mainKey, "subagents/a")
		childB := childKey(mainKey, "subagents/b")
		appendEntries(t, ctx, store, mainKey, entry("main"))
		appendEntries(t, ctx, store, childA, entry("a"))
		appendEntries(t, ctx, store, childB, entry("b"))
		deleteEntries(t, ctx, store, childA)
		expectEntries(t, load(t, ctx, store, mainKey), []qoder.SessionStoreEntry{entry("main")})
		expectEntries(t, load(t, ctx, store, childA), nil)
		expectEntries(t, load(t, ctx, store, childB), []qoder.SessionStoreEntry{entry("b")})
	})

	test("lists only subpaths in the requested session", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		other := qoder.SessionKey{ProjectKey: mainKey.ProjectKey, SessionID: "other"}
		appendEntries(t, ctx, store, childKey(mainKey, "subagents/a"), entry("a"))
		appendEntries(t, ctx, store, childKey(mainKey, "subagents/b"), entry("b"))
		appendEntries(t, ctx, store, childKey(other, "subagents/c"), entry("c"))
		expectSubkeys(t, ctx, store, mainKey, "subagents/a", "subagents/b")
	})

	test("excludes the main transcript from subkey listings", func(t *testing.T, ctx context.Context, store qoder.SessionStore) {
		appendEntries(t, ctx, store, mainKey, entry("main"))
		expectSubkeys(t, ctx, store, mainKey)
		expectSubkeys(t, ctx, store, qoder.SessionKey{ProjectKey: "missing", SessionID: "missing"})
	})
}

func childKey(parent qoder.SessionKey, subpath string) qoder.SessionKey {
	parent.Subpath = &subpath
	return parent
}

func appendEntries(t *testing.T, ctx context.Context, store qoder.SessionStore, key qoder.SessionKey, entries ...qoder.SessionStoreEntry) {
	t.Helper()
	if err := store.Append(ctx, key, entries); err != nil {
		t.Fatalf("append %v: %v", key, err)
	}
}

func load(t *testing.T, ctx context.Context, store qoder.SessionStore, key qoder.SessionKey) []qoder.SessionStoreEntry {
	t.Helper()
	entries, err := store.Load(ctx, key)
	if err != nil {
		t.Fatalf("load %v: %v", key, err)
	}
	return entries
}

func listSessions(t *testing.T, ctx context.Context, store qoder.SessionStore, projectKey string) []qoder.SessionStoreSession {
	t.Helper()
	lister, ok := store.(qoder.SessionStoreLister)
	if !ok {
		t.Skip("store does not implement qoder.SessionStoreLister")
	}
	sessions, err := lister.ListSessions(ctx, projectKey)
	if err != nil {
		t.Fatalf("list sessions in %q: %v", projectKey, err)
	}
	return sessions
}

func deleteEntries(t *testing.T, ctx context.Context, store qoder.SessionStore, key qoder.SessionKey) {
	t.Helper()
	deleter, ok := store.(qoder.SessionStoreDeleter)
	if !ok {
		t.Skip("store does not implement qoder.SessionStoreDeleter")
	}
	if err := deleter.Delete(ctx, key); err != nil {
		t.Fatalf("delete %v: %v", key, err)
	}
}

func expectSubkeys(t *testing.T, ctx context.Context, store qoder.SessionStore, key qoder.SessionKey, want ...string) {
	t.Helper()
	lister, ok := store.(qoder.SessionStoreSubkeyLister)
	if !ok {
		t.Skip("store does not implement qoder.SessionStoreSubkeyLister")
	}
	got, err := lister.ListSubkeys(ctx, qoder.SessionMainKey{ProjectKey: key.ProjectKey, SessionID: key.SessionID})
	if err != nil {
		t.Fatalf("list subkeys for %v: %v", key, err)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("subkeys = %v, want %v", got, want)
	}
}
