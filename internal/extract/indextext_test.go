package extract

import "testing"

func TestIndexTextWithoutFactsIsContent(t *testing.T) {
	const content = "the sky is blue"
	if got := IndexText(content, false); got != content {
		t.Fatalf("got %q, want the content unchanged", got)
	}
}

func TestIndexTextAppendsFacts(t *testing.T) {
	const fact = "We decided to use Postgres instead of SQLite because we need concurrent writes from multiple replicas."
	content := "notes from the call\n\n" + fact
	want := content + "\n\ndecision: " + fact
	if got := IndexText(content, false); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
