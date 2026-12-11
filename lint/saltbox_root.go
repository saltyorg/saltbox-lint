package lint

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// DefaultSaltboxRoot is where Saltbox installs its checkout.
const DefaultSaltboxRoot = "/srv/git/saltbox"

// externalSaltbox is the Saltbox checkout a Sandbox project reads for role
// metadata and schemas. Its files are read fresh on every load and never
// become project sources: they are outside the project root.
type externalSaltbox struct {
	root  string
	files map[string][]byte
	metas []*roleMeta
}

// attachSaltbox resolves the Saltbox checkout for a Sandbox project:
// an explicit setting must name a checkout; without one, a CI run fails and
// other runs fall back to the default location or skip the cross-repository
// checks with a note.
func attachSaltbox(p *Project, opts Options) error {
	if p.Name == "saltbox" {
		schemas, err := readOwnRoleSchemas(p.Root)
		if err != nil {
			return err
		}
		p.roleSchemas = schemas
		return nil
	}
	if p.Name != "sandbox" {
		return nil
	}
	root := opts.SaltboxRoot
	if root == "" {
		if opts.SaltboxRootRequired {
			return fmt.Errorf("checking Sandbox in CI needs the Saltbox checkout: set --saltbox-root or SALTBOX_LINT_SALTBOX_ROOT")
		}
		if opts.SaltboxRootDefault == "" || !saltboxCheckout(opts.SaltboxRootDefault) {
			p.Notes = append(p.Notes, "no Saltbox checkout found; checks that need Saltbox's role metadata were skipped (set --saltbox-root or SALTBOX_LINT_SALTBOX_ROOT)")
			return nil
		}
		root = opts.SaltboxRootDefault
	} else if !saltboxCheckout(root) {
		return fmt.Errorf("saltbox root %s is not a Saltbox checkout (no saltbox.yml)", root)
	}
	external, err := readSaltbox(root)
	if err != nil {
		return err
	}
	p.saltbox = external
	return nil
}

// meta is Saltbox's metadata file at name, or nil when the file isn't one
// YAML document the linter could parse.
func (e *externalSaltbox) meta(name string) *roleMeta {
	for _, m := range e.metas {
		if m.source.Path == name {
			return m
		}
	}
	return nil
}

func saltboxCheckout(root string) bool {
	name, _, err := inspectProjectIdentity(root)
	return err == nil && name == "saltbox"
}

// saltboxMetadataPatterns are the Saltbox files a Sandbox check reads.
var saltboxMetadataPatterns = []string{"roles/*/meta/" + roleMetadataFile, "resources/roles/*/meta/" + roleMetadataFile, retiredRolesDirectory + "/*.yml", "schema/saltbox_role.v*.schema.json"}

func readSaltbox(root string) (*externalSaltbox, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve Saltbox root %s: %w", root, err)
	}
	files, err := os.OpenRoot(absolute)
	if err != nil {
		return nil, fmt.Errorf("open Saltbox root %s: %w", absolute, err)
	}
	defer func() { _ = files.Close() }()
	external := &externalSaltbox{root: absolute, files: map[string][]byte{}}
	var names []string
	for _, pattern := range saltboxMetadataPatterns {
		matches, err := fs.Glob(files.FS(), pattern)
		if err != nil {
			return nil, fmt.Errorf("list Saltbox %s: %w", pattern, err)
		}
		names = append(names, matches...)
	}
	slices.Sort(names)
	for _, name := range names {
		data, err := fs.ReadFile(files.FS(), name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read Saltbox %s: %w", name, err)
		}
		external.files[name] = data
		if path.Ext(name) == ".json" {
			continue
		}
		// Saltbox's own lint run reports invalid metadata; here an unreadable
		// file is simply not part of the catalog.
		source, _ := Parse(name, data)
		if m := parseRoleMeta(source); m != nil {
			m.external = true
			external.metas = append(external.metas, m)
		}
	}
	return external, nil
}
