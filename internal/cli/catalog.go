package cli

import (
	"fmt"

	catalogdata "github.com/valise-dev/valise-cli/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/catalog/catalogfile"
)

// loadCatalog loads and validates the catalog embedded in the binary.
func loadCatalog() (*catalog.Catalog, error) {
	c, err := catalogfile.Load(catalogdata.FS())
	if err != nil {
		return nil, fmt.Errorf("load the tool catalog: %w", err)
	}
	return c, nil
}
