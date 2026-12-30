// Independent ACP peer: the CLI test executable has lcx's Go build identity
// and must be refused by the same recursion guard as a renamed release.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"time"
)

func main() {
	if len(os.Args) != 2 || os.Getenv("LCX_ACP_DEPTH") != "1" {
		os.Exit(1)
	}
	decoder := json.NewDecoder(os.Stdin)
	respond := func(method, result string) {
		var frame struct {
			ID     int
			Method string
		}
		if decoder.Decode(&frame) != nil || frame.Method != method {
			os.Exit(2)
		}
		fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%d,\"result\":%s}\n", frame.ID, result)
	}
	respond("initialize", `{"protocolVersion":1}`)
	if os.Args[1] == "models-peer" {
		respond("session/new", `{"sessionId":"no-export","models":{"currentModelId":"vendor/m","availableModels":[{"modelId":"vendor/m","name":"External"}]}}`)
		if decoder.Decode(new(any)) == nil {
			os.Exit(3)
		}
		return
	}
	respond("session/new", `{"sessionId":"cli"}`)
	var frame struct{ Method string }
	if decoder.Decode(&frame) != nil || frame.Method != "session/prompt" {
		os.Exit(3)
	}
	fmt.Println(`{"jsonrpc":"2.0","id":"p","method":"session/request_permission","params":{"sessionId":"cli","toolCall":{"title":"Edit file?"},"options":[{"optionId":"y","kind":"allow_once","name":"Yes"}]}}`)
	// Fail after the CLI is actually waiting at the terminal.
	for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
		if _, err := os.Stat("awaiting-input"); err == nil {
			os.Exit(4)
		}
		time.Sleep(10 * time.Millisecond)
	}
	os.Exit(5)
}
