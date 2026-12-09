// Command model runs a model file the way hittable would: it installs the
// llama.cpp server into modellab/runtime, starts one model at a time, and
// lets you talk to it. `./lab` calls it; you rarely need to run it directly.
//
//	go run ./cmd/model setup                  install the llama.cpp server program
//	go run ./cmd/model ask --gguf F "TEXT"    one question, one answer
//	go run ./cmd/model test --gguf F          each job once, with times and memory
//	go run ./cmd/model serve --gguf F         keep it running at 127.0.0.1:8090
//	go run ./cmd/model agent --gguf F         the coding agent, in this folder
package main

import (
	"fmt"
	"os"
)

func main() {
	modelCmd.AddCommand(agentCmd)
	if err := modelCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
