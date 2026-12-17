package main

import (
	_ "embed"
	"encoding/json"
)

//go:embed frontend/package.json
var packageJSON []byte

var appVersion = func() string {
	var meta struct{ Version string }
	if err := json.Unmarshal(packageJSON, &meta); err != nil {
		panic(err)
	}
	return meta.Version
}()
