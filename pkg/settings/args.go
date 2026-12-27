package settings

import (
	"errors"
	"strconv"
	"strings"

	"github.com/leonelquinteros/gotext"

	"github.com/Jguer/yay/v13/pkg/settings/parser"
)

func (c *Configuration) ParseCommandLine(a *parser.Arguments) error {
	if err := a.Parse(); err != nil {
		return err
	}

	return c.extractYayOptions(a)
}

func (c *Configuration) extractYayOptions(a *parser.Arguments) error {
	if value, multiple, ok := a.GetArg("parallelbuilds"); ok {
		n, err := strconv.Atoi(value)
		if err != nil || multiple || n < 1 {
			return errors.New(gotext.Get("--parallelbuilds requires a single positive integer"))
		}
		c.ParallelBuilds = n
		a.DelArg("parallelbuilds")
	}

	for option, value := range a.Options {
		if c.handleOption(option, value.First()) {
			a.DelArg(option)
		}
	}

	// --save writes the configuration before dispatching the operation.
	if c.SaveConfig {
		if err := c.ValidateBuildFlags(); err != nil {
			return err
		}
	}

	c.AURURL = strings.TrimRight(c.AURURL, "/")

	// if AurRPCURL is set, use that for /rpc calls
	if c.AURRPCURL == "" {
		c.AURRPCURL = c.AURURL + "/rpc?"
		return nil
	}

	if !strings.HasSuffix(c.AURRPCURL, "?") {
		if strings.HasSuffix(c.AURRPCURL, "/rpc") {
			c.AURRPCURL += "?"
		} else {
			c.AURRPCURL = strings.TrimRight(c.AURRPCURL, "/") + "/rpc?"
		}
	}
	return nil
}

// ValidateBuildFlags runs before any makepkg command, including source downloads.
// Workers must not run pacman transactions or redirect builds to a shared directory.
func (c *Configuration) ValidateBuildFlags() error {
	if c.ParallelBuilds <= 1 {
		return nil
	}
	flags := strings.Fields(c.MFlags)
	for i, flag := range flags {
		if incompatibleBuildFlag(flag, i == len(flags)-1) {
			return errors.New(gotext.Get("makepkg option %s is incompatible with parallel builds, use --parallelbuilds 1", flag))
		}
	}
	return nil
}

func incompatibleBuildFlag(flag string, last bool) bool {
	// yay appends its operation after MFlags. An option terminator or
	// missing argument could turn --printsrcinfo into a full package build.
	if flag == "--" {
		return true
	}
	if strings.HasPrefix(flag, "--") {
		// makepkg accepts unambiguous prefixes of long options.
		name, _, hasValue := strings.Cut(flag, "=")
		if last && !hasValue {
			for _, option := range []string{"--key", "--config"} {
				if strings.HasPrefix(option, name) {
					return true
				}
			}
		}
		for _, option := range []string{"--install", "--syncdeps", "--rmdeps", "--dir"} {
			if len(name) > 2 && strings.HasPrefix(option, name) {
				return true
			}
		}
		return false
	}

	// Short options can be grouped. Everything following -p is its argument.
	if short, ok := strings.CutPrefix(flag, "-"); ok {
		options, path, hasPathFlag := strings.Cut(short, "p")
		return strings.ContainsAny(options, "isrD") || (last && hasPathFlag && path == "")
	}
	return false
}

func (c *Configuration) handleOption(option, value string) bool {
	boolValue, err := strconv.ParseBool(value)
	if err != nil {
		boolValue = true
	}

	switch option {
	case "aururl":
		c.AURURL = value
	case "aurrpcurl":
		c.AURRPCURL = value
	case "save":
		c.SaveConfig = boolValue
	case "afterclean", "cleanafter":
		c.CleanAfter = boolValue
	case "keepsrc":
		c.KeepSrc = boolValue
	case "debug":
		c.Debug = boolValue
		return !boolValue
	case "devel":
		c.Devel = boolValue
	case "topdown":
		c.BottomUp = false
	case "bottomup":
		c.BottomUp = true
	case "singlelineresults":
		c.SingleLineResults = true
	case "doublelineresults":
		c.SingleLineResults = false
	case "completioninterval":
		n, err := strconv.Atoi(value)
		if err == nil {
			c.CompletionInterval = n
		}
	case "sortby":
		c.SortBy = value
	case "searchby":
		c.SearchBy = value
	case "noconfirm":
		NoConfirm = boolValue
	case "config":
		c.PacmanConf = value
	case "redownload":
		c.ReDownload = "yes"
	case "redownloadall":
		c.ReDownload = "all"
	case "noredownload":
		c.ReDownload = "no"
	case "rebuild":
		c.ReBuild = parser.RebuildModeYes
	case "rebuildall":
		c.ReBuild = parser.RebuildModeAll
	case "rebuildtree":
		c.ReBuild = parser.RebuildModeTree
	case "norebuild":
		c.ReBuild = parser.RebuildModeNo
	case "batchinstall":
		c.BatchInstall = boolValue
	case "answerclean":
		c.AnswerClean = value
	case "noanswerclean":
		c.AnswerClean = ""
	case "answerdiff":
		c.AnswerDiff = value
	case "noanswerdiff":
		c.AnswerDiff = ""
	case "answeredit":
		c.AnswerEdit = value
	case "noansweredit":
		c.AnswerEdit = ""
	case "answerupgrade":
		c.AnswerUpgrade = value
	case "noanswerupgrade":
		c.AnswerUpgrade = ""
	case "gpgflags":
		c.GpgFlags = value
	case "mflags":
		c.MFlags = value
	case "gitflags":
		c.GitFlags = value
	case "builddir":
		c.BuildDir = value
	case "editor":
		c.Editor = value
	case "editorflags":
		c.EditorFlags = value
	case "makepkg":
		c.MakepkgBin = value
	case "makepkgconf":
		c.MakepkgConf = value
	case "nomakepkgconf":
		c.MakepkgConf = ""
	case "pacman":
		c.PacmanBin = value
	case "git":
		c.GitBin = value
	case "gpg":
		c.GpgBin = value
	case "sudo":
		c.SudoBin = value
	case "sudoflags":
		c.SudoFlags = value
	case "requestsplitn":
		n, err := strconv.Atoi(value)
		if err == nil && n > 0 {
			c.RequestSplitN = n
		}
	case "sudoloop":
		c.SudoLoop = boolValue
	case "provides":
		c.Provides = boolValue
	case "pgpfetch":
		c.PGPFetch = boolValue
	case "cleanmenu":
		c.CleanMenu = boolValue
	case "diffmenu":
		c.DiffMenu = boolValue
	case "editmenu":
		c.EditMenu = boolValue
	case "useask":
		c.UseAsk = boolValue
	case "combinedupgrade":
		c.CombinedUpgrade = boolValue
	case "a", "aur":
		c.Mode = parser.ModeAUR
	case "N", "repo":
		c.Mode = parser.ModeRepo
	case "removemake":
		c.RemoveMake = "yes"
	case "noremovemake":
		c.RemoveMake = "no"
	case "askremovemake":
		c.RemoveMake = "ask"
	case "askyesremovemake":
		c.RemoveMake = "askyes"
	case "separatesources":
		c.SeparateSources = boolValue
	default:
		return false
	}

	return true
}
