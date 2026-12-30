package config

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

const (
	slotSavePathFlag     = "--slot-save-path"
	defaultParallelSlots = "1"
)

var (
	parallelFlags  = []string{"-np", "--parallel"}
	unifiedKVFlags = []string{"-kvu", "--kv-unified", "-no-kvu", "--no-kv-unified", "--kv-unified-per-slot"}
)

func slotCacheParallelSlots(model Model, settings LlamaSlotCache) (int, error) {
	if !slices.Contains(model.Types, ModelTypeChatCompletion) && !slices.Contains(model.Types, ModelTypeAnthropic) {
		return 0, fmt.Errorf("needs type %s or %s", ModelTypeChatCompletion, ModelTypeAnthropic)
	}
	if settings.Path == "" {
		return 0, errors.New("path is empty and the user cache folder is unknown, set path")
	}

	parallel := defaultParallelSlots
	for i, arg := range model.Args {
		flag := llamaServerFlag(arg)
		switch {
		case flag == slotSavePathFlag:
			return 0, fmt.Errorf("sets %s itself, remove %s", slotSavePathFlag, arg)
		case slices.Contains(unifiedKVFlags, flag):
			return 0, fmt.Errorf("does not support %s: unified KV purges idle slots that aim keeps cached", arg)
		case slices.Contains(parallelFlags, flag):
			if i+1 == len(model.Args) {
				return 0, fmt.Errorf("needs a slot count after %s", arg)
			}
			parallel = model.Args[i+1]
		}
	}
	slots, err := strconv.Atoi(parallel)
	if err != nil || slots < 1 {
		return 0, fmt.Errorf("needs a positive slot count, not -np %s", parallel)
	}
	return slots, nil
}

func llamaServerFlag(arg string) string {
	if strings.HasPrefix(arg, "--") {
		return strings.ReplaceAll(arg, "_", "-")
	}
	return arg
}
