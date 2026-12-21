package ialpm

import (
	"fmt"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	questionInstallIgnorepkg = 1 << 0
	questionSelectProvider   = 1 << 5
)

// These fields mirror alpm_question_select_provider_t and alpm_list_t.
type providerQuestion struct {
	kind, answer          int32
	providers, dependency uintptr
}

type providerListNode struct {
	data, prev, next uintptr
}

type provider struct {
	name, repository string
}

type providerQuestionBindings struct {
	copyMemory     func(unsafe.Pointer, uintptr, uintptr)
	packageName    func(uintptr) string
	packageDB      func(uintptr) uintptr
	repositoryName func(uintptr) string
	dependencyText func(uintptr) *byte
	stringLength   func(*byte) uintptr
	free           func(*byte)
}

func newProviderQuestionBindings() (providerQuestionBindings, error) {
	var bindings providerQuestionBindings
	// dyalpm loads libalpm globally before the callback is installed.
	for _, binding := range []struct {
		name string
		fn   any
	}{
		{"memcpy", &bindings.copyMemory},
		{"alpm_pkg_get_name", &bindings.packageName},
		{"alpm_pkg_get_db", &bindings.packageDB},
		{"alpm_db_get_name", &bindings.repositoryName},
		{"alpm_dep_compute_string", &bindings.dependencyText},
		{"strlen", &bindings.stringLength},
		{"free", &bindings.free},
	} {
		symbol, err := purego.Dlsym(purego.RTLD_DEFAULT, binding.name)
		if err != nil {
			return bindings, fmt.Errorf("resolve provider question symbol %s: %w", binding.name, err)
		}
		purego.RegisterFunc(binding.fn, symbol)
	}

	return bindings, nil
}

func (b providerQuestionBindings) decode(ptr uintptr) ([]provider, string) {
	var question providerQuestion
	b.copyMemory(unsafe.Pointer(&question), ptr, unsafe.Sizeof(question))

	var providers []provider
	var node providerListNode
	for ptr := question.providers; ptr != 0; ptr = node.next {
		b.copyMemory(unsafe.Pointer(&node), ptr, unsafe.Sizeof(node))
		providers = append(providers, provider{
			name:       b.packageName(node.data),
			repository: b.repositoryName(b.packageDB(node.data)),
		})
	}

	if dependency := b.dependencyText(question.dependency); dependency != nil {
		defer b.free(dependency)
		return providers, string(unsafe.Slice(dependency, b.stringLength(dependency)))
	}

	return providers, ""
}
