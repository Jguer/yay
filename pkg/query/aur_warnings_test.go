package query

import (
	"io"
	"strings"
	"testing"

	"github.com/Jguer/aur"
	alpm "github.com/Jguer/dyalpm"
	"github.com/stretchr/testify/assert"

	"github.com/Jguer/yay/v13/pkg/db/mock"
	"github.com/Jguer/yay/v13/pkg/text"
)

func TestAddToWarningsFromRepo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		validation alpm.PkgValidation
		local      string
		ignore     bool
		want       []string
	}{
		{"signed and AUR newer", alpm.PkgValidationSignature | alpm.PkgValidationSHA256Sum, "1.0-1", false, []string{"foo"}},
		{"unsigned", alpm.PkgValidationNone, "1.0-1", false, nil},
		{"signed same version", alpm.PkgValidationSignature, "2.0-1", false, nil},
		{"signed but ignored", alpm.PkgValidationSignature, "1.0-1", true, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			remote := map[string]alpm.Package{"foo": &mock.Package{
				PName: "foo", PVersion: tt.local, PValidation: tt.validation, PShouldIgnore: tt.ignore,
			}}
			w := NewWarnings(text.NewLogger(io.Discard, io.Discard, strings.NewReader(""), false, "test"))
			w.AddToWarnings(remote, &aur.Pkg{Name: "foo", Version: "2.0-1", Maintainer: "m"})
			assert.Equal(t, tt.want, w.FromRepo)
		})
	}
}
