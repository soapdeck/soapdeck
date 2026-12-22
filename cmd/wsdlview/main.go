//go:build js && wasm

// Command wsdlview is the WSDL viewer on soapdeck.dev, compiled to WebAssembly. It parses WSDL files in the
// browser with the same code as the app (internal/wsdl) and never touches the network.
//
//	GOOS=js GOARCH=wasm go build -trimpath -ldflags="-s -w" -o wsdl.wasm ./cmd/wsdlview
//
// It defines one JavaScript function, soapdeckLoadWSDL(main, files), where files maps file names to their
// text. It returns a JSON string: the parsed definitions, or {"error": "..."}.
package main

import (
	"encoding/json"
	"fmt"
	"syscall/js"

	"github.com/soapdeck/soapdeck/internal/wsdl"
)

func load(_ js.Value, args []js.Value) (result any) {
	defer func() { // a bug in the parser must not kill the page's only Go instance
		if r := recover(); r != nil {
			result = errorJSON(fmt.Sprintf("internal error: %v", r))
		}
	}()
	if len(args) != 2 {
		return errorJSON("usage: soapdeckLoadWSDL(main, files)")
	}
	files := map[string][]byte{}
	keys := js.Global().Get("Object").Call("keys", args[1])
	for i := 0; i < keys.Length(); i++ {
		k := keys.Index(i).String()
		files[k] = []byte(args[1].Get(k).String())
	}
	d, err := wsdl.LoadFiles(args[0].String(), files)
	if err != nil {
		return errorJSON(err.Error())
	}
	b, err := json.Marshal(d)
	if err != nil {
		return errorJSON(err.Error())
	}
	return string(b)
}

func errorJSON(msg string) string {
	b, _ := json.Marshal(map[string]string{"error": msg})
	return string(b)
}

func main() {
	js.Global().Set("soapdeckLoadWSDL", js.FuncOf(load))
	js.Global().Call("dispatchEvent", js.Global().Get("Event").New("soapdeck-wsdl-ready"))
	select {}
}
