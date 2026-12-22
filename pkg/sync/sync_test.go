package sync

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Jguer/yay/v13/pkg/settings"
	"github.com/Jguer/yay/v13/pkg/text"
)

// Not parallel: ContinueTask reads the global settings.NoConfirm.
func TestConfirmRepoTakeovers(t *testing.T) {
	logger := func(input string) *text.Logger {
		return text.NewLogger(io.Discard, io.Discard, strings.NewReader(input), false, "test")
	}
	takeovers := []string{"foo -> foo"}

	assert.NoError(t, confirmRepoTakeovers(logger(""), nil))
	assert.NoError(t, confirmRepoTakeovers(logger("y\n"), takeovers))
	assert.ErrorAs(t, confirmRepoTakeovers(logger("\n"), takeovers), new(*settings.ErrUserAbort), "default is no")

	settings.NoConfirm = true
	defer func() { settings.NoConfirm = false }()
	assert.ErrorAs(t, confirmRepoTakeovers(logger(""), takeovers), new(*settings.ErrUserAbort), "--noconfirm aborts")
}
