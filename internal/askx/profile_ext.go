package askx

import "os"

// resolveProfileExt applies the profile extensions in order: style alias, user style file,
// soul, coretools validation. homeDir is the askx home.
func resolveProfileExt(homeDir, name string, p *Profile) error {
	normalizeStyle(p)
	if err := expandStyleFile(homeDir, p); err != nil {
		return err
	}
	if err := resolveSoul(homeDir, p); err != nil {
		return err
	}
	if err := validateCoreTools(name, *p); err != nil {
		return err
	}
	return nil
}

func askxHome() string { return home(os.Getenv) }
