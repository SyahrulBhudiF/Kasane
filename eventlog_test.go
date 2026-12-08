package main

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/syahrulbhudif/kasane/internal/drive"
)

func TestEventLogWritesAndRedacts(t *testing.T) {
	log := newEventLog(filepath.Join(t.TempDir(), "logs", "kasane.log"))
	log.Write("info", "connected https://example.com/session?token=abc")
	log.Write("error", "token ya29.abcdefghijklmnop")
	data, err := log.Read()
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if strings.Contains(text, "example.com") || strings.Contains(text, "ya29.") {
		t.Fatalf("log leaked a URL or token: %q", text)
	}
	if !strings.Contains(text, "[url]") || !strings.Contains(text, "[redacted]") {
		t.Fatalf("log did not record redacted entries: %q", text)
	}
}

func TestRecordActivityWritesLog(t *testing.T) {
	a := testApp(t, &fakeTokenStore{token: drive.Token{AccessToken: "fixture"}}, &fakeConnector{}, &connectionConfig{
		Provider: providerGoogleDrive, ClientID: "client", RootID: "root", RootName: "Example Drive",
	})
	a.recordActivity("Connected Google Drive")
	data, err := a.events.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "Connected Google Drive") {
		t.Fatalf("activity was not logged: %q", data)
	}
}
