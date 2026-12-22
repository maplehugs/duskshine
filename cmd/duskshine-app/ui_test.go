package main

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"
)

// TestSpanish catches UI text added without its Spanish translation, and
// translations of text that no longer exists.
func TestSpanish(t *testing.T) {
	read := func(f string) string {
		b, err := ui.ReadFile("ui/" + f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	es := map[string]string{}
	body := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(read("es.js")), "window.ES = "), ";")
	if err := json.Unmarshal([]byte(body), &es); err != nil {
		t.Fatal(err)
	}
	// names, and words that are the same in Spanish
	same := map[string]bool{"duskshine": true, "Email": true, "Host": true, "Hosting": true, "App": true, "Relay": true,
		"Sunshine": true, "Moonlight": true, "GitHub": true}

	page, js := read("index.html"), read("app.js")
	used := page + js
	want := []string{}
	for _, m := range regexp.MustCompile(`>([^<>]*[A-Za-z][^<>]*)<`).FindAllStringSubmatch(page[strings.Index(page, "<body>"):], -1) {
		want = append(want, strings.TrimSpace(html.UnescapeString(m[1])))
	}
	for _, m := range regexp.MustCompile(`\bt\("((?:[^"\\]|\\.)+)"\)`).FindAllStringSubmatch(js, -1) {
		want = append(want, m[1])
	}
	for _, s := range want {
		if es[s] == "" && !same[s] {
			t.Errorf("no Spanish for %q", s)
		}
	}
	goErrors := map[string]bool{"duskshine is already running on this computer": true, "the server didn't answer": true,
		"still connecting to the network": true, "already connected to a computer": true,
		"Permission wasn't granted": true,
		"Sunshine is missing from the duskshine folder. Extract the download again; an antivirus may have removed it.":  true,
		"Moonlight is missing from the duskshine folder. Extract the download again; an antivirus may have removed it.": true}
	for s := range es {
		if !strings.Contains(used, s) && !goErrors[s] {
			t.Errorf("unused translation %q", s)
		}
	}
}
