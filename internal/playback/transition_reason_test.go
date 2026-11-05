package playback

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	api "ux-music-sidecar/api/generated/go"
)

// emittedReasons is the closed set of playback.transitioned reasons that the
// Go playback core can emit, keyed by the transaction operation name.
var emittedReasons = map[string]api.PlaybackTransitionedReason{
	"createPlaybackSession":    api.PlaybackTransitionedReasonCreatePlaybackSession,
	"closePlaybackSession":     api.PlaybackTransitionedReasonClosePlaybackSession,
	"commandPlayback":          api.PlaybackTransitionedReasonCommandPlayback,
	"replaceQueue":             api.PlaybackTransitionedReasonReplaceQueue,
	"editQueue":                api.PlaybackTransitionedReasonEditQueue,
	"setQueuePolicy":           api.PlaybackTransitionedReasonSetQueuePolicy,
	"setPlaybackProcessing":    api.PlaybackTransitionedReasonSetPlaybackProcessing,
	"attachPlaybackEngine":     api.PlaybackTransitionedReasonAttachPlaybackEngine,
	"detachPlaybackEngine":     api.PlaybackTransitionedReasonDetachPlaybackEngine,
	"claimPlaybackTarget":      api.PlaybackTransitionedReasonClaimPlaybackTarget,
	"setPlaybackOutput":        api.PlaybackTransitionedReasonSetPlaybackOutput,
	"reportPlaybackEngine":     api.PlaybackTransitionedReasonReportPlaybackEngine,
	"observeHostState":         api.PlaybackTransitionedReasonObserveHostState,
	"activateOffline":          api.PlaybackTransitionedReasonActivateOffline,
	"completeOfflineReconcile": api.PlaybackTransitionedReasonCompleteOfflineReconcile,
	"recover":                  api.PlaybackTransitionedReasonRecover,
	"no_playable_entries":      api.PlaybackTransitionedReasonNoPlayableEntries,
}

// nonEmittingOperations are transaction operations whose commits never publish
// the playback topic, so they never produce playback.transitioned.
var nonEmittingOperations = map[string]bool{
	"acceptOfflineObservations": true,
	"appendPlayObservations":    true,
	// Host output observations publish only the outputs topic.
	"observeHostOutputs": true,
}

func TestTransitionReasonMapsEveryEmittedReason(t *testing.T) {
	for op, want := range emittedReasons {
		got, ok := transitionReason(op)
		if !ok {
			t.Errorf("%q is emitted by Go but has no contract reason", op)
			continue
		}
		if got != want || !got.Valid() {
			t.Errorf("%q mapped to %q, want %q", op, got, want)
		}
	}
	if _, ok := transitionReason("acceptOfflineObservations"); ok {
		t.Error("a non-emitting operation must not map to a contract reason")
	}
}

// TestEveryTransactionOperationIsClassified scans the playback package source
// for every literal transaction operation name. Each one must either be a
// contract reason or be listed as non-emitting, and every contract reason must
// still be produced by some operation, so the enum can neither miss a Go reason
// nor keep a stale one.
func TestEveryTransactionOperationIsClassified(t *testing.T) {
	ops := transactionOperationLiterals(t)
	for op := range ops {
		if nonEmittingOperations[op] {
			continue
		}
		if _, ok := transitionReason(op); !ok {
			t.Errorf("transaction operation %q can commit but has no contract reason", op)
		}
	}
	for op := range emittedReasons {
		if op == "no_playable_entries" {
			continue
		}
		if !ops[op] {
			t.Errorf("contract reason %q matches no transaction operation in Go", op)
		}
	}
}

func transactionOperationLiterals(t *testing.T) map[string]bool {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	ops := map[string]bool{}
	fset := token.NewFileSet()
	var names []string
	for _, e := range entries {
		name := e.Name()
		if filepath.Ext(name) == ".go" && !strings.HasSuffix(name, "_test.go") {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			var callee string
			switch fun := call.Fun.(type) {
			case *ast.Ident:
				callee = fun.Name
			case *ast.SelectorExpr:
				callee = fun.Sel.Name
			default:
				return true
			}
			index := -1
			switch callee {
			case "mutate", "mutateLocked":
				index = 3
			case "claimLocked":
				index = 2
			}
			if index < 0 || index >= len(call.Args) {
				return true
			}
			lit, ok := call.Args[index].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			if value != "" {
				ops[value] = true
			}
			return true
		})
	}
	return ops
}
