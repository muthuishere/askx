package askx

import (
	"fmt"
	"os"
)

// resolveProfileExt applies the profile extensions in order: style alias, user style file,
// soul, coretools validation. homeDir is the askx home.
func resolveProfileExt(homeDir, name string, p *Profile) error {
	if p.Type == typeJev {
		if err := validateJevProfile(name, *p); err != nil {
			return err
		}
		return fmt.Errorf("%w: profile %q is a judgement profile (type: jev); use: askx jev is|pick|rank|filter|ask -p %s ...", ErrConfig, name, name)
	}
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
	if err := validateCommands(name, *p); err != nil {
		return fmt.Errorf("%w: %v", ErrConfig, err)
	}
	return nil
}

func askxHome() string { return home(os.Getenv) }
