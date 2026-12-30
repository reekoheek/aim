package config

import (
	"slices"
	"testing"
)

func TestExpandArgs(t *testing.T) {
	t.Setenv("HOST", "machine-name")
	t.Setenv("PORT", "1")
	t.Setenv("AIM_TEST_DIR", "/models")
	t.Setenv("AIM_TEST_EMPTY", "")
	tests := []struct {
		name    string
		arg     string
		want    string
		wantErr string
	}{
		{name: "host set by aim wins", arg: "${HOST}", want: "127.0.0.1"},
		{name: "port set by aim wins", arg: "${PORT}", want: "8090"},
		{name: "several inside a value", arg: "--listen=${HOST}:${PORT}", want: "--listen=127.0.0.1:8090"},
		{name: "environment of aim", arg: "${AIM_TEST_DIR}/m.gguf", want: "/models/m.gguf"},
		{name: "empty variable", arg: "a${AIM_TEST_EMPTY}b", want: "ab"},
		{name: "escaped", arg: "$${PORT}", want: "${PORT}"},
		{name: "without braces", arg: "$PORT ~ $", want: "$PORT ~ $"},
		{name: "braces without dollar", arg: `{port} {"a":1}`, want: `{port} {"a":1}`},
		{name: "unclosed", arg: "${PORT", want: "${PORT"},
		{name: "unset variable", arg: "x${AIM_TEST_UNSET}", wantErr: `argument "x${AIM_TEST_UNSET}": environment variable AIM_TEST_UNSET is not set`},
		{name: "default value syntax", arg: "${PORT:-1}", wantErr: `argument "${PORT:-1}": "PORT:-1" is not an environment variable name, write $${ for a literal ${`},
		{name: "empty name", arg: "${}", wantErr: `argument "${}": "" is not an environment variable name, write $${ for a literal ${`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			args := []string{tt.arg}
			got, err := serverVariables(8090).expandArgs(args)
			if args[0] != tt.arg {
				t.Errorf("configured argument changed to %q", args[0])
			}
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Errorf("error %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || !slices.Equal(got, []string{tt.want}) {
				t.Errorf("got %q, %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestLoadRejectsUnsetVariable(t *testing.T) {
	expectLoadError(t, localModel("type: image\nbin: x\nargs: [\"${AIM_TEST_UNSET}\"]"), `model "m": argument "${AIM_TEST_UNSET}": environment variable AIM_TEST_UNSET is not set`)
}

func TestLoadModelEnv(t *testing.T) {
	t.Setenv("AIM_TEST_DIR", "/inherited")
	tests := []struct {
		name     string
		env      string
		wantEnv  []string
		wantArgs []string
	}{
		{name: "without env", env: "{}", wantArgs: []string{"/inherited", "127.0.0.1:8090"}},
		{name: "sorted plain values", env: `{ KV_Q8: 1, EMPTY: "" }`, wantEnv: []string{"EMPTY=", "KV_Q8=1"}, wantArgs: []string{"/inherited", "127.0.0.1:8090"}},
		{name: "overrides aim's environment", env: `{ AIM_TEST_DIR: /own }`, wantEnv: []string{"AIM_TEST_DIR=/own"}, wantArgs: []string{"/own", "127.0.0.1:8090"}},
		{name: "extends the value it overrides", env: `{ AIM_TEST_DIR: "${AIM_TEST_DIR}/${PORT}" }`, wantEnv: []string{"AIM_TEST_DIR=/inherited/8090"}, wantArgs: []string{"/inherited/8090", "127.0.0.1:8090"}},
		{name: "overrides host", env: `{ HOST: 0.0.0.0 }`, wantEnv: []string{"HOST=0.0.0.0"}, wantArgs: []string{"/inherited", "0.0.0.0:8090"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadText(t, localModel("type: image\nbin: x\nport: 8090\nargs: [\"${AIM_TEST_DIR}\", \"${HOST}:${PORT}\"]\nenv: "+tt.env))
			if err != nil {
				t.Fatal(err)
			}
			if model := cfg.Models["m"]; !slices.Equal(model.Env, tt.wantEnv) || !slices.Equal(model.Args, tt.wantArgs) {
				t.Errorf("env %q, args %q, want %q, %q", model.Env, model.Args, tt.wantEnv, tt.wantArgs)
			}
		})
	}
}

func TestLoadRejectsInvalidEnv(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want string
	}{
		{name: "port", env: "PORT: 1", want: `model "m": env PORT is set by aim, use port`},
		{name: "invalid name", env: "A-B: x", want: `model "m": env "A-B" is not an environment variable name`},
		{name: "unset variable", env: `A: "${AIM_TEST_UNSET}"`, want: `model "m": env A: environment variable AIM_TEST_UNSET is not set`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expectLoadError(t, localModel("type: image\nbin: x\nenv: { "+tt.env+" }"), tt.want)
		})
	}
}
