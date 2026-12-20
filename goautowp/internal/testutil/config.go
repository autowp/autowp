package testutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/autowp/goautowp/internal/config"
)

var errMissingClient = errors.New("no matching Keycloak service client in test realm")

// LoadConfig uses the same service client as the realm imported by the test Compose stack.
func LoadConfig(path string) config.Config {
	cfg := config.LoadConfig(path)
	if cfg.Keycloak.ClientSecret != "" {
		return cfg
	}

	data, err := fs.ReadFile(os.DirFS(path), "tests/testdata/keycloak/realm.json")
	if err != nil {
		panic(fmt.Errorf("read Keycloak test realm: %w", err))
	}

	var realm struct {
		Realm   string `json:"realm"`
		Clients []struct {
			ID     string `json:"clientId"`
			Secret string `json:"secret"`
		} `json:"clients"`
	}

	err = json.Unmarshal(data, &realm)
	if err != nil {
		panic(fmt.Errorf("decode Keycloak test realm: %w", err))
	}

	for _, client := range realm.Clients {
		if realm.Realm == cfg.Keycloak.Realm && client.ID == cfg.Keycloak.ClientID && client.Secret != "" {
			cfg.Keycloak.ClientSecret = client.Secret

			return cfg
		}
	}

	panic(errMissingClient)
}
