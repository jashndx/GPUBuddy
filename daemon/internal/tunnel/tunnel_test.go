package tunnel

import "testing"

func TestExtractURL(t *testing.T) {
	banner := `2026-12-25T19:00:00Z INF |  https://solar-pine-8472.trycloudflare.com  |`
	got, ok := ExtractURL(banner)
	if !ok {
		t.Fatal("expected URL to be extracted")
	}
	want := "https://solar-pine-8472.trycloudflare.com"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}

	if _, ok := ExtractURL("https://example.com/not-a-tunnel"); ok {
		t.Fatal("expected non-trycloudflare URL to be rejected")
	}
}
