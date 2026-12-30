package config

import "testing"

func TestSlotCacheParallelSlots(t *testing.T) {
	chat := []string{ModelTypeChatCompletion}
	settings := LlamaSlotCache{Path: "/slots"}
	tests := []struct {
		name     string
		types    []string
		settings LlamaSlotCache
		args     []string
		want     int
		wantErr  string
	}{
		{name: "short flag", types: chat, settings: settings, args: []string{"-np", "2"}, want: 2},
		{name: "long flag", types: []string{ModelTypeAnthropic}, settings: settings, args: []string{"--parallel", "3"}, want: 3},
		{name: "last flag wins", types: chat, settings: settings, args: []string{"-np", "2", "--parallel", "4"}, want: 4},
		{name: "last flag is invalid", types: chat, settings: settings, args: []string{"-np", "2", "-np", "-1"}, wantErr: "needs a positive slot count, not -np -1"},
		{name: "missing flag", types: chat, settings: settings, args: []string{"-c", "4096"}, wantErr: "needs the slot count in args, such as -np, 1"},
		{name: "flag without value", types: chat, settings: settings, args: []string{"-np"}, wantErr: "needs the slot count in args, such as -np, 1"},
		{name: "zero slots", types: chat, settings: settings, args: []string{"-np", "0"}, wantErr: "needs a positive slot count, not -np 0"},
		{name: "slots are not a number", types: chat, settings: settings, args: []string{"-np", "auto"}, wantErr: "needs a positive slot count, not -np auto"},
		{name: "own slot save path", types: chat, settings: settings, args: []string{"-np", "1", "--slot-save-path", "/x"}, wantErr: "sets --slot-save-path itself, remove --slot-save-path"},
		{name: "own slot save path with underscores", types: chat, settings: settings, args: []string{"--slot_save_path", "/x"}, wantErr: "sets --slot-save-path itself, remove --slot_save_path"},
		{name: "model without slot endpoints", types: []string{ModelTypeSystemOne}, settings: settings, args: []string{"-np", "1"}, wantErr: "needs type chat-completion or anthropic"},
		{name: "unknown path", types: chat, args: []string{"-np", "1"}, wantErr: "path is empty and the user cache folder is unknown, set path"},
	}
	for _, flag := range []string{"-kvu", "--kv-unified", "--kv_unified", "-no-kvu", "--no-kv-unified", "--kv-unified-per-slot"} {
		tests = append(tests, struct {
			name     string
			types    []string
			settings LlamaSlotCache
			args     []string
			want     int
			wantErr  string
		}{name: flag, types: chat, settings: settings, args: []string{"-np", "1", flag}, wantErr: "does not support " + flag + ": unified KV purges idle slots that aim keeps cached"})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := slotCacheParallelSlots(Model{Types: tt.types, Args: tt.args}, tt.settings)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("error %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("got %d, %v, want %d", got, err, tt.want)
			}
		})
	}
}

func TestLoadChecksSlotCacheFlagsFromTemplate(t *testing.T) {
	expectLoadError(t, `
templates: { base: ["${PORT}", -np, 1, --slot-save-path, /x] }
providers: { gpu: { type: local } }
models: { m: { type: chat-completion, provider: gpu, bin: x, template: base, middlewares: [llama-slot-cache] } }
`, `model "m": middleware "llama-slot-cache": sets --slot-save-path itself`)
}

func TestLoadNeedsKnownSlotPathOnlyWhenUsed(t *testing.T) {
	for _, name := range []string{"HOME", "XDG_CACHE_HOME", "LocalAppData"} {
		t.Setenv(name, "")
	}
	if _, err := loadText(t, localModel("type: chat-completion\nbin: x\nargs: [\"${PORT}\"]")); err != nil {
		t.Errorf("model without the middleware rejected: %v", err)
	}
	expectLoadError(t, localModel("type: chat-completion\nbin: x\nmiddlewares: [llama-slot-cache]\nargs: [\"${PORT}\", -np, 1]"), "user cache folder is unknown")
}
