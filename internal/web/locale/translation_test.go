package locale

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

func TestAllPanelTranslationsParse(t *testing.T) {
	b := i18n.NewBundle(language.English)
	b.RegisterUnmarshalFunc("json", json.Unmarshal)
	if err := parseTranslationFiles(os.DirFS(".."), b); err != nil {
		t.Fatal(err)
	}
}
