//go:build !integration

package upgrade

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	aur "github.com/Jguer/aur"
	"github.com/stretchr/testify/assert"

	alpm "github.com/Jguer/dyalpm"

	"github.com/Jguer/yay/v13/pkg/db/mock"
	"github.com/Jguer/yay/v13/pkg/text"
	"github.com/Jguer/yay/v13/pkg/vcs"
)

func Test_upAUR(t *testing.T) {
	t.Parallel()

	type args struct {
		remote          map[string]alpm.Package
		aurdata         map[string]*aur.Pkg
		enableDowngrade bool
	}
	tests := []struct {
		name string
		args args
		want UpSlice
	}{
		{
			name: "No Updates",
			args: args{
				remote: map[string]alpm.Package{
					"hello":     &mock.Package{PName: "hello", PVersion: "2.0.0"},
					"local_pkg": &mock.Package{PName: "local_pkg", PVersion: "1.1.0"},
					"ignored":   &mock.Package{PName: "ignored", PVersion: "1.0.0", PShouldIgnore: true},
				},
				aurdata: map[string]*aur.Pkg{
					"hello":   {Version: "2.0.0", Name: "hello"},
					"ignored": {Version: "2.0.0", Name: "ignored"},
				},
			},
			want: UpSlice{Repos: []string{"aur"}, Up: []Upgrade{}},
		},
		{
			name: "Simple Update",
			args: args{
				remote: map[string]alpm.Package{
					"hello": &mock.Package{PName: "hello", PVersion: "2.0.0"},
				},
				aurdata: map[string]*aur.Pkg{"hello": {Version: "2.1.0", Name: "hello"}},
			},
			want: UpSlice{Repos: []string{"aur"}, Up: []Upgrade{{Name: "hello", Repository: "aur", LocalVersion: "2.0.0", RemoteVersion: "2.1.0"}}},
		},
		{
			name: "Downgrade",
			args: args{
				remote: map[string]alpm.Package{
					"hello": &mock.Package{PName: "hello", PVersion: "2.0.0"},
				},
				aurdata:         map[string]*aur.Pkg{"hello": {Version: "1.0.0", Name: "hello"}},
				enableDowngrade: true,
			},
			want: UpSlice{Repos: []string{"aur"}, Up: []Upgrade{{Name: "hello", Repository: "aur", LocalVersion: "2.0.0", RemoteVersion: "1.0.0"}}},
		},
		{
			name: "Downgrade Disabled",
			args: args{
				remote: map[string]alpm.Package{
					"hello": &mock.Package{PName: "hello", PVersion: "2.0.0"},
				},
				aurdata:         map[string]*aur.Pkg{"hello": {Version: "1.0.0", Name: "hello"}},
				enableDowngrade: false,
			},
			want: UpSlice{Repos: []string{"aur"}, Up: []Upgrade{}},
		},
		{
			name: "Mixed Updates Downgrades",
			args: args{
				enableDowngrade: true,
				remote: map[string]alpm.Package{
					"up":      &mock.Package{PName: "up", PVersion: "2.0.0"},
					"same":    &mock.Package{PName: "same", PVersion: "3.0.0"},
					"down":    &mock.Package{PName: "down", PVersion: "1.1.0"},
					"ignored": &mock.Package{PName: "ignored", PVersion: "1.0.0", PShouldIgnore: true},
				},
				aurdata: map[string]*aur.Pkg{
					"up":      {Version: "2.1.0", Name: "up"},
					"same":    {Version: "3.0.0", Name: "same"},
					"down":    {Version: "1.0.0", Name: "down"},
					"ignored": {Version: "2.0.0", Name: "ignored"},
				},
			},
			want: UpSlice{Repos: []string{"aur"}, Up: []Upgrade{
				{Name: "up", Repository: "aur", LocalVersion: "2.0.0", RemoteVersion: "2.1.0"},
				{Name: "down", Repository: "aur", LocalVersion: "1.1.0", RemoteVersion: "1.0.0"},
			}},
		},
		{
			name: "Ignore LastModified When Version Is Unchanged",
			args: args{
				remote: map[string]alpm.Package{
					"hello": &mock.Package{PName: "hello", PVersion: "2.0.0"},
				},
				aurdata: map[string]*aur.Pkg{"hello": {Version: "2.0.0", Name: "hello", LastModified: 9999999999}},
			},
			want: UpSlice{Repos: []string{"aur"}, Up: []Upgrade{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := UpAUR(text.NewLogger(io.Discard, os.Stderr, strings.NewReader(""), false, "test"),
				tt.args.remote, tt.args.aurdata, tt.args.enableDowngrade)
			assert.ElementsMatch(t, tt.want.Repos, got.Repos)
			assert.ElementsMatch(t, tt.want.Up, got.Up)
			assert.Equal(t, len(tt.want.Up), len(got.Up))
		})
	}
}

func Test_upDevel(t *testing.T) {
	t.Parallel()

	type args struct {
		remote  map[string]alpm.Package
		aurdata map[string]*aur.Pkg
		cached  vcs.Store
	}
	tests := []struct {
		name     string
		args     args
		want     UpSlice
		finalLen int
	}{
		{
			name: "No Updates",
			args: args{
				cached: &vcs.Mock{},
				remote: map[string]alpm.Package{
					"hello":     &mock.Package{PName: "hello", PVersion: "2.0.0"},
					"local_pkg": &mock.Package{PName: "local_pkg", PVersion: "1.1.0"},
					"ignored":   &mock.Package{PName: "ignored", PVersion: "1.0.0", PShouldIgnore: true},
				},
				aurdata: map[string]*aur.Pkg{
					"hello":   {Version: "2.0.0", Name: "hello"},
					"ignored": {Version: "2.0.0", Name: "ignored"},
				},
			},
			want: UpSlice{Repos: []string{"devel"}},
		},
		{
			name:     "Simple Update",
			finalLen: 3,
			args: args{
				cached: &vcs.Mock{
					ToUpgradeReturn: []string{"hello", "hello4"},
				},
				remote: map[string]alpm.Package{
					"hello":  &mock.Package{PName: "hello", PVersion: "2.0.0"},
					"hello2": &mock.Package{PName: "hello2", PVersion: "3.0.0"},
					"hello4": &mock.Package{PName: "hello4", PVersion: "4.0.0"},
				},
				aurdata: map[string]*aur.Pkg{
					"hello":  {Version: "2.0.0", Name: "hello", LastModified: 1700000000},
					"hello2": {Version: "2.0.0", Name: "hello2"},
					"hello4": {Version: "2.0.0", Name: "hello4", LastModified: 1700000004},
				},
			},
			want: UpSlice{
				Repos: []string{"devel"}, Up: []Upgrade{
					{
						Name:          "hello",
						Repository:    "devel",
						LocalVersion:  "2.0.0",
						RemoteVersion: "latest-commit",
						LastModified:  1700000000,
					},
					{
						Name:          "hello4",
						Repository:    "devel",
						LocalVersion:  "4.0.0",
						RemoteVersion: "latest-commit",
						LastModified:  1700000004,
					},
				},
			},
		},
		{
			name:     "No update returned",
			finalLen: 1,
			args: args{
				cached: &vcs.Mock{ToUpgradeReturn: []string{}},
				remote: map[string]alpm.Package{
					"hello": &mock.Package{PName: "hello", PVersion: "2.0.0"},
				},
				aurdata: map[string]*aur.Pkg{"hello": {Version: "2.0.0", Name: "hello"}},
			},
			want: UpSlice{Repos: []string{"devel"}},
		},
		{
			name:     "No update returned - ignored",
			finalLen: 1,
			args: args{
				cached: &vcs.Mock{
					ToUpgradeReturn: []string{"hello"},
				},
				remote: map[string]alpm.Package{
					"hello": &mock.Package{PName: "hello", PVersion: "2.0.0", PShouldIgnore: true},
				},
				aurdata: map[string]*aur.Pkg{"hello": {Version: "2.0.0", Name: "hello"}},
			},
			want: UpSlice{Repos: []string{"devel"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := UpDevel(t.Context(),
				text.NewLogger(io.Discard, os.Stderr, strings.NewReader(""), false, "test"),
				tt.args.remote, tt.args.aurdata, tt.args.cached)
			assert.ElementsMatch(t, tt.want.Up, got.Up)
		})
	}
}

func Test_upDevelWarnsWithoutVCSInfo(t *testing.T) {
	t.Parallel()

	remote := map[string]alpm.Package{
		"hello": &mock.Package{PName: "hello", PVersion: "2.0.0"},
	}
	aurdata := map[string]*aur.Pkg{"hello": {Version: "2.0.0", Name: "hello"}}

	tests := []struct {
		name     string
		remote   map[string]alpm.Package
		cached   vcs.Store
		wantWarn bool
	}{
		{
			name:     "warns when vcs info store is empty",
			remote:   remote,
			cached:   &vcs.Mock{},
			wantWarn: true,
		},
		{
			name:   "no warning when vcs info exists",
			remote: remote,
			cached: &vcs.Mock{
				OriginsByPackage: map[string]vcs.OriginInfoByURL{"hello": {}},
			},
			wantWarn: false,
		},
		{
			name:     "no warning without foreign packages",
			remote:   map[string]alpm.Package{},
			cached:   &vcs.Mock{},
			wantWarn: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var buf bytes.Buffer
			UpDevel(t.Context(),
				text.NewLogger(&buf, io.Discard, strings.NewReader(""), false, "test"),
				tt.remote, aurdata, tt.cached)

			if tt.wantWarn {
				assert.Contains(t, buf.String(), "--gendb")
			} else {
				assert.NotContains(t, buf.String(), "--gendb")
			}
		})
	}
}
