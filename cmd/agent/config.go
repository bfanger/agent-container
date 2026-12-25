package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
)

type Config struct {
	DockerDesktop bool   `json:"docker-desktop"`
	Orbstack      bool   `json:"orbstack"`
	LlamaSwap     string `json:"llama-swap"`
	Proxy         string `json:"proxy"`
	ClaudeProxy   bool   `json:"claude-proxy"`
	WritableGit   bool   `json:"writable-git"`
	NoGit         bool   `json:"no-git"`
	Harness       string `json:"harness"`
	DockerImage   string `json:"docker-image"`
	Dry           bool   `json:"dry"`
}

func (c *Config) applyConfigJSON(file string) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return fmt.Errorf("reading config failed: %w", err)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(c); err != nil {
		return fmt.Errorf("invalid config %s: %w", file, err)
	}
	return nil
}

func (c *Config) applyFlags(flags *flag.FlagSet) {
	fields := map[string]reflect.Value{}
	for field, value := range reflect.ValueOf(c).Elem().Fields() {
		fields[field.Tag.Get("json")] = value
	}
	flags.Visit(func(f *flag.Flag) {
		if field, ok := fields[f.Name]; ok {
			field.Set(reflect.ValueOf(f.Value.(flag.Getter).Get()))
		}
	})
}
