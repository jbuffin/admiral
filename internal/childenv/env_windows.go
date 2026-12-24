package childenv

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// freshBlock is the environment Windows would give a program the user started now.
func freshBlock() ([]string, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE, &token); err != nil {
		return nil, fmt.Errorf("open the process token: %w", err)
	}
	defer token.Close()
	env, err := token.Environ(false)
	if err != nil {
		return nil, fmt.Errorf("CreateEnvironmentBlock: %w", err)
	}
	return env, nil
}
