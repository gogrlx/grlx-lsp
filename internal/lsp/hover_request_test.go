package lsp

import (
	"context"
	"strings"
	"testing"
	"time"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"github.com/gogrlx/grlx-lsp/internal/schema"
)

func TestHoverRequests(t *testing.T) {
	const docURI = "file:///hover.grlx"
	const source = `steps:
  config:
    file.managed:
      - name: /tmp/config
      - source: salt://config
      - requisites:
        - require: setup
`
	handler := NewHandler(schema.DefaultRegistry())
	handler.updateDocument(docURI, source)
	handler.updateDocument("file:///ingredient.grlx", "file")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	serverStream, clientStream := jsonrpc2.NewChannelStreamPair(8)
	server := jsonrpc2.NewConn(serverStream)
	client := jsonrpc2.NewConn(clientStream)
	defer server.Close()
	defer client.Close()
	server.Go(ctx, handler.Handle)
	client.Go(ctx, func(context.Context, *jsonrpc2.Request) (any, error) { return nil, nil })

	tests := []struct {
		name            string
		uri             string
		line, character uint32
		want            []string
	}{
		{"ingredient", "file:///ingredient.grlx", 0, 2, []string{"**file**", "Methods:", "file.managed"}},
		{"method", docURI, 2, 10, []string{"### file.managed", "| Property |", "`source`"}},
		{"property", docURI, 4, 10, []string{"### `source`", "Used by `file.managed`", "- Type: `string`", "- Required: yes"}},
		{"requisite", docURI, 6, 13, []string{"**require**", "Run this step only after"}},
		{"unknown word", docURI, 1, 4, nil},
		{"whitespace", docURI, 2, 0, nil},
		{"past last line", docURI, 100, 0, nil},
		{"unopened document", "file:///missing.grlx", 2, 10, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var result *protocol.Hover
			_, err := client.Call(ctx, "textDocument/hover", map[string]any{
				"textDocument": map[string]any{"uri": test.uri},
				"position":     protocol.Position{Line: test.line, Character: test.character},
			}, &result)
			if err != nil {
				t.Fatal(err)
			}
			if test.want == nil {
				if result != nil {
					t.Fatalf("expected null hover, got %#v", result)
				}
				return
			}
			if result == nil {
				t.Fatal("expected hover, got null")
			}
			content, ok := result.Contents.(*protocol.MarkupContent)
			if !ok {
				t.Fatalf("expected MarkupContent, got %T", result.Contents)
			}
			if content.Kind != protocol.MarkupKindMarkdown {
				t.Fatalf("expected markdown, got %q", content.Kind)
			}
			for _, want := range test.want {
				if !strings.Contains(content.Value, want) {
					t.Errorf("hover %q missing %q", content.Value, want)
				}
			}
		})
	}
}
