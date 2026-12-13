package jsonedit_test

import (
	"strings"
	"testing"

	"github.com/eleboucher/memini/internal/jsonedit"
)

var entry = map[string]any{"command": "/bin/memini", "args": []string{"mcp"}}

func TestSet(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{
			name: "empty file",
			src:  "",
			want: "{\n  \"mcpServers\": {\n    \"memini\": {\n      \"args\": [\n        \"mcp\"\n      ],\n      \"command\": \"/bin/memini\"\n    }\n  }\n}\n",
		},
		{
			name: "other keys, order, number spelling and indentation are kept",
			src:  "{\n    \"zeta\": 1.50,\n    \"big\": 12345678901234567890,\n    \"alpha\": {\"x\": [1,2 , 3]},\n    \"mcpServers\": {\n        \"other\": {\"command\": \"x\"}\n    }\n}\n",
			want: "{\n    \"zeta\": 1.50,\n    \"big\": 12345678901234567890,\n    \"alpha\": {\"x\": [1,2 , 3]},\n    \"mcpServers\": {\n        \"other\": {\"command\": \"x\"},\n        \"memini\": {\n            \"args\": [\n                \"mcp\"\n            ],\n            \"command\": \"/bin/memini\"\n        }\n    }\n}\n",
		},
		{
			name: "missing parent object is created after the last member",
			src:  "{\n\t\"theme\": \"dark\"\n}\n",
			want: "{\n\t\"theme\": \"dark\",\n\t\"mcpServers\": {\n\t\t\"memini\": {\n\t\t\t\"args\": [\n\t\t\t\t\"mcp\"\n\t\t\t],\n\t\t\t\"command\": \"/bin/memini\"\n\t\t}\n\t}\n}\n",
		},
		{
			name: "empty parent object on one line",
			src:  "{\n  \"mcpServers\": {}\n}",
			want: "{\n  \"mcpServers\": {\n    \"memini\": {\n      \"args\": [\n        \"mcp\"\n      ],\n      \"command\": \"/bin/memini\"\n    }\n  }\n}",
		},
		{
			name: "existing entry is replaced in place",
			src:  "{\n  \"mcpServers\": {\n    \"memini\": {\"command\": \"old\", \"args\": []},\n    \"z\": {}\n  }\n}\n",
			want: "{\n  \"mcpServers\": {\n    \"memini\": {\n      \"args\": [\n        \"mcp\"\n      ],\n      \"command\": \"/bin/memini\"\n    },\n    \"z\": {}\n  }\n}\n",
		},
		{
			name: "comments and trailing commas survive",
			src:  "// settings\n{\n  \"a\": 1, // about a\n  /* block */\n  \"mcpServers\": {\n    \"other\": {}, // keep\n  },\n}\n",
			want: "// settings\n{\n  \"a\": 1, // about a\n  /* block */\n  \"mcpServers\": {\n    \"other\": {}, // keep\n    \"memini\": {\n      \"args\": [\n        \"mcp\"\n      ],\n      \"command\": \"/bin/memini\"\n    }\n  },\n}\n",
		},
		{
			name: "a comment after the last member stays with it",
			src:  "{\n  \"a\": 1 // about a\n}\n",
			want: "{\n  \"a\": 1, // about a\n  \"mcpServers\": {\n    \"memini\": {\n      \"args\": [\n        \"mcp\"\n      ],\n      \"command\": \"/bin/memini\"\n    }\n  }\n}\n",
		},
		{
			name: "one-line document",
			src:  `{"a":1,"mcpServers":{"o":{}}}`,
			want: `{"a":1,"mcpServers":{"o":{}, "memini": {"args":["mcp"],"command":"/bin/memini"}}}`,
		},
		{
			name: "braces and comment markers inside strings are not structure",
			src:  "{\n  \"note\": \"}{ // not a comment /* nor this */ \\\" ,\",\n  \"mcpServers\": {\n  }\n}\n",
			want: "{\n  \"note\": \"}{ // not a comment /* nor this */ \\\" ,\",\n  \"mcpServers\": {\n    \"memini\": {\n      \"args\": [\n        \"mcp\"\n      ],\n      \"command\": \"/bin/memini\"\n    }\n  }\n}\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := jsonedit.Set([]byte(c.src), entry, "mcpServers", "memini")
			if err != nil {
				t.Fatalf("Set: %v", err)
			}
			if string(got) != c.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, c.want)
			}
			// Setting the same value again changes nothing.
			again, err := jsonedit.Set(got, entry, "mcpServers", "memini")
			if err != nil || string(again) != string(got) {
				t.Errorf("second Set changed the document (%v):\n%s", err, again)
			}
			// Deleting it leaves a document that still parses, without the entry.
			gone, found, err := jsonedit.Delete(got, "mcpServers", "memini")
			if err != nil || !found {
				t.Fatalf("Delete: found=%v err=%v", found, err)
			}
			if _, ok, err := jsonedit.Get(gone, "mcpServers", "memini"); ok || err != nil {
				t.Errorf("entry still present after Delete (%v):\n%s", err, gone)
			}
		})
	}
}

func TestSetRefusesWhatItCannotEditSafely(t *testing.T) {
	for name, src := range map[string]string{
		"truncated":               `{"mcpServers": {`,
		"not an object":           `[1, 2]`,
		"parent is not an object": `{"mcpServers": "nope"}`,
		"two documents":           `{} {}`,
		"unterminated comment":    "{} /* x",
		"bare word":               `{"a": yes}`,
	} {
		if got, err := jsonedit.Set([]byte(src), entry, "mcpServers", "memini"); err == nil {
			t.Errorf("%s: accepted, produced %s", name, got)
		}
	}
}

func TestDelete(t *testing.T) {
	for _, c := range []struct{ name, src, want string }{
		{"last of several", "{\n  \"s\": {\n    \"a\": 1,\n    \"memini\": {\"x\": 1}\n  }\n}\n", "{\n  \"s\": {\n    \"a\": 1\n  }\n}\n"},
		{"first of several", "{\n  \"s\": {\n    \"memini\": {\"x\": 1},\n    \"b\": 2\n  }\n}\n", "{\n  \"s\": {\n    \"b\": 2\n  }\n}\n"},
		{"middle", "{\n  \"s\": {\n    \"a\": 1,\n    \"memini\": {},\n    \"b\": 2\n  }\n}\n", "{\n  \"s\": {\n    \"a\": 1,\n    \"b\": 2\n  }\n}\n"},
		{"only member", "{\n  \"s\": {\n    \"memini\": {\"x\": 1}\n  },\n  \"t\": 1\n}\n", "{\n  \"s\": {},\n  \"t\": 1\n}\n"},
		{"only member with trailing comma", "{\n  \"s\": {\n    \"memini\": {},\n  },\n}\n", "{\n  \"s\": {},\n}\n"},
		{"a comment on the previous member's line is kept", "{\n  \"s\": {\n    \"a\": 1, // about a\n    \"memini\": {}\n  }\n}\n", "{\n  \"s\": {\n    \"a\": 1 // about a\n  }\n}\n"},
		{"a comment before a trailing-comma last member is kept", "{\n  \"s\": {\n    \"a\": 1, // about a\n    \"memini\": {},\n  }\n}\n", "{\n  \"s\": {\n    \"a\": 1, // about a\n  }\n}\n"},
		{"one line", `{"s":{"a":1, "memini": {"x":[1]}}}`, `{"s":{"a":1}}`},
		{"last with trailing comma", "{\n  \"s\": {\n    \"a\": 1,\n    \"memini\": {},\n  }\n}\n", "{\n  \"s\": {\n    \"a\": 1,\n  }\n}\n"},
	} {
		got, found, err := jsonedit.Delete([]byte(c.src), "s", "memini")
		if err != nil || !found {
			t.Errorf("%s: found=%v err=%v", c.name, found, err)
			continue
		}
		if string(got) != c.want {
			t.Errorf("%s: got:\n%s\nwant:\n%s", c.name, got, c.want)
		}
	}
	for _, src := range []string{"", "{}", `{"s": {"other": 1}}`, `{"s": 3}`} {
		got, found, err := jsonedit.Delete([]byte(src), "s", "memini")
		if err != nil || found || string(got) != src {
			t.Errorf("absent entry in %q: found=%v err=%v got=%q", src, found, err, got)
		}
	}
}

func TestGetReadsThroughCommentsAndTrailingCommas(t *testing.T) {
	src := "{ // c\n \"a\": {\"b\": [1, 2,], },\n}"
	v, ok, err := jsonedit.Get([]byte(src), "a", "b")
	if err != nil || !ok || len(v.([]any)) != 2 {
		t.Errorf("Get = %v, %v, %v", v, ok, err)
	}
	std, err := jsonedit.Standardize([]byte(src))
	if err != nil || len(std) != len(src) || strings.Contains(string(std), "//") {
		t.Errorf("Standardize = %q, %v", std, err)
	}
}
