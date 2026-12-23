package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leonelquinteros/gotext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInterruptCancelsContext(t *testing.T) {
	ctx, stop := newSignalContext()
	defer stop()

	process, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}

	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("interrupt did not cancel context")
	}
}

func TestInitGotext(t *testing.T) {
	const (
		msgid  = "Searching AUR for updates..."
		french = "Recherche AUR..."
	)

	dir := t.TempDir()
	catalogDir := filepath.Join(dir, "fr", "LC_MESSAGES")
	require.NoError(t, os.MkdirAll(catalogDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(catalogDir, "yay.po"),
		[]byte("msgid \""+msgid+"\"\nmsgstr \""+french+"\"\n"), 0o600))

	oldLocalePath, oldLocales := localePath, gotext.GetLocales()
	t.Cleanup(func() {
		localePath = oldLocalePath
		gotext.SetLocales(oldLocales)
	})

	tests := []struct {
		name                          string
		language, lcAll, lcMsgs, lang string
		want                          string
	}{
		{name: "LANG=C ignores LANGUAGE", language: "fr", lang: "C", want: msgid},
		{name: "LANG=C.UTF-8 ignores LANGUAGE", language: "fr", lang: "C.UTF-8", want: msgid},
		{name: "LC_MESSAGES=C ignores LANGUAGE", language: "fr", lcMsgs: "C", lang: "fr_FR.UTF-8", want: msgid},
		{name: "LC_ALL=C ignores LANGUAGE", language: "fr", lcAll: "C", lang: "fr_FR.UTF-8", want: msgid},
		{name: "LC_ALL=POSIX ignores LANGUAGE", language: "fr", lcAll: "POSIX", want: msgid},
		{name: "LC_ALL wins over LANG=C", language: "fr", lcAll: "fr_FR.UTF-8", lang: "C", want: french},
		{name: "LANGUAGE wins over other locales", language: "fr:en", lang: "en_US.UTF-8", want: french},
		{name: "LANGUAGE without a locale", language: "fr", want: french},
		{name: "LANGUAGE=C", language: "C", lang: "fr_FR.UTF-8", want: msgid},
		{name: "LANG without LANGUAGE", lang: "fr_FR.UTF-8", want: french},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("LOCALE_PATH", dir)
			t.Setenv("LANGUAGE", tt.language)
			t.Setenv("LC_ALL", tt.lcAll)
			t.Setenv("LC_MESSAGES", tt.lcMsgs)
			t.Setenv("LANG", tt.lang)

			initGotext()

			assert.Equal(t, tt.want, gotext.Get(msgid))
		})
	}
}
