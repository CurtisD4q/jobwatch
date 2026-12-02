package screens

import (
	"os"
	"testing"
)

// The screens record what they change under $XDG_DATA_HOME; a test must
// never write into the real one.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "jobwatch-screens")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_DATA_HOME", dir)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}
