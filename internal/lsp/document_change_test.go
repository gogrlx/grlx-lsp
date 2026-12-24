package lsp

import (
	"context"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"github.com/gogrlx/grlx-lsp/internal/schema"
)

// Exercise the wire decoder as well as the document cache: full-sync edits must
// replace both the source text and parsed recipe used by editor features.
func TestDocumentChangesThroughJSONRPC(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	serverStream, clientStream := jsonrpc2.NewChannelStreamPair(8)
	server := jsonrpc2.NewConn(serverStream)
	client := jsonrpc2.NewConn(clientStream)
	defer server.Close()
	defer client.Close()
	handler := NewHandler(schema.DefaultRegistry())
	handler.SetConn(server)
	server.Go(ctx, handler.Handle)
	notifications := make(chan protocol.PublishDiagnosticsParams, 8)
	client.Go(ctx, func(_ context.Context, request *jsonrpc2.Request) (any, error) {
		if request.Method() == "textDocument/publishDiagnostics" {
			var params protocol.PublishDiagnosticsParams
			if err := protocol.Unmarshal(request.Params(), &params); err != nil {
				return nil, err
			}
			select {
			case notifications <- params:
			case <-ctx.Done():
			}
		}
		return nil, nil
	})
	const docURI = "file:///editing.grlx"
	const otherURI = "file:///untouched.grlx"
	const otherText = "steps:\n  untouched:\n    file.exists:\n      - name: /tmp/other\n"
	handler.updateDocument(otherURI, otherText)
	other := handler.getDocument(otherURI)
	receive := func(t *testing.T, wantDiagnostics bool) {
		t.Helper()
		select {
		case params := <-notifications:
			if string(params.URI) != docURI {
				t.Fatalf("diagnostics URI = %q, want %q", params.URI, docURI)
			}
			if (len(params.Diagnostics) > 0) != wantDiagnostics {
				t.Fatalf("diagnostics = %+v, want nonempty: %v", params.Diagnostics, wantDiagnostics)
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for diagnostics")
		}
	}
	if err := client.Notify(ctx, "textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": docURI, "languageId": "grlx", "version": 1, "text": "steps: [invalid]"},
	}); err != nil {
		t.Fatal(err)
	}
	receive(t, true)
	const valid = "steps:\n  repaired:\n    file.exists:\n      - name: /tmp/repaired\n"
	tests := []struct {
		name            string
		changes         []map[string]string
		wantText        string
		wantStep        string
		wantDiagnostics bool
	}{
		{"repair invalid recipe", []map[string]string{{"text": valid}}, valid, "repaired", false},
		{"last full replacement wins", []map[string]string{{"text": "steps: [invalid]"}, {"text": otherText}}, otherText, "untouched", false},
		{"new parse error", []map[string]string{{"text": "steps: [invalid]"}}, "steps: [invalid]", "", true},
		{"empty replacement clears recipe", []map[string]string{{"text": ""}}, "", "", false},
	}
	for index, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := client.Notify(ctx, "textDocument/didChange", map[string]any{
				"textDocument":   map[string]any{"uri": docURI, "version": index + 2},
				"contentChanges": test.changes,
			}); err != nil {
				t.Fatal(err)
			}
			receive(t, test.wantDiagnostics)
			doc := handler.getDocument(docURI)
			if doc == nil {
				t.Fatal("changed document missing")
			}
			if doc.content != test.wantText {
				t.Fatalf("content = %q, want %q", doc.content, test.wantText)
			}
			if doc.recipe == nil {
				t.Fatal("parsed recipe missing")
			}
			if test.wantStep != "" {
				if len(doc.recipe.Steps) != 1 || doc.recipe.Steps[0].ID != test.wantStep {
					t.Fatalf("stale parsed steps: %+v", doc.recipe.Steps)
				}
			} else if len(doc.recipe.Steps) != 0 {
				t.Fatalf("expected no steps, got %+v", doc.recipe.Steps)
			}
			if handler.getDocument(otherURI) != other {
				t.Fatal("change replaced unrelated document")
			}
		})
	}
}
