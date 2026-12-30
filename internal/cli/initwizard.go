package cli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/valise-dev/valise-cli/internal/catalog"
	"github.com/valise-dev/valise-cli/internal/starter"
	"github.com/valise-dev/valise-cli/internal/termsafe"
)

// wizard is what the questions of valise init start from.
type wizard struct {
	catalog *catalog.Catalog
	// envs are the environment packages of --env; empty asks for them.
	envs []string
	// choices are the tools envs offer.
	choices []starter.Choice
}

// runWizard asks with the checklist of deps.reviewer for the environment
// packages, unless w has some, and the tools, then whether to write path,
// and writes it. Cancelling any question writes nothing and is no error.
func runWizard(path string, w wizard, opts initOptions, deps dependencies, out *lineWriter) error {
	err := askAndWrite(path, w, opts, deps, out)
	if errors.Is(err, errReviewCancelled) {
		out.printf("Cancelled. Nothing was written.\n")
		return out.err
	}
	return err
}

// askAndWrite is runWizard, returning errReviewCancelled when the person
// cancels or answers no.
func askAndWrite(path string, w wizard, opts initOptions, deps dependencies, out *lineWriter) error {
	if len(w.envs) == 0 {
		envs, err := deps.reviewer.SelectTools("What do you work with? Check none to choose from the whole catalog",
			envOptions(w.catalog))
		if err != nil {
			return err
		}
		w.envs = envs
		if len(envs) == 0 {
			w.choices = starter.AllChoices(w.catalog)
		} else if w.choices, err = starter.Choices(w.catalog, envs); err != nil {
			return err
		}
	}
	available, unavailable := availableHere(w.catalog, w.choices, deps.platform)
	ids, err := deps.reviewer.SelectTools(fmt.Sprintf("Tools to write to %s", termsafe.String(path)),
		starterOptions(w.catalog, available))
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		out.printf("No tools selected; nothing was written.\n")
		return out.err
	}
	var written []starter.Choice
	for _, choice := range available {
		if slices.Contains(ids, choice.ID) {
			choice.Default = true
			written = append(written, choice)
		}
	}
	data, err := encodeStarter(w.catalog, w.envs, ids, deps.now)
	if err != nil {
		return err
	}
	printStarter(out, w.catalog, written, unavailable)
	out.printf("\n")
	// Never ask about a file whose content could not be shown.
	if out.err != nil {
		return out.err
	}
	ok, err := deps.reviewer.Confirm(writeQuestion(path))
	if err != nil {
		return err
	}
	if !ok {
		return errReviewCancelled
	}
	return writeStarter(path, data, opts, deps, out)
}

// envOptions returns a row per environment package of c, all unchecked.
func envOptions(c *catalog.Catalog) []toolOption {
	ids := c.EnvIDs()
	options := make([]toolOption, 0, len(ids))
	for _, id := range ids {
		if e, ok := c.Env(id); ok {
			options = append(options, toolOption{ID: id, Section: e.Title, Label: e.Description, Off: true})
		}
	}
	return options
}

// starterOptions returns a row per choice, with the recommended ones
// checked.
func starterOptions(c *catalog.Catalog, choices []starter.Choice) []toolOption {
	width := 0
	for _, choice := range choices {
		width = max(width, len(choice.ID))
	}
	options := make([]toolOption, len(choices))
	for i, choice := range choices {
		t, _ := c.Tool(choice.ID)
		options[i] = toolOption{
			ID: choice.ID, Section: choice.Group, Label: fmt.Sprintf("%-*s  %s", width, choice.ID, t.Description),
			Off: !choice.Default, Note: choice.Note,
		}
	}
	return options
}
