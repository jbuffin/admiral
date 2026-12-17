package cli

import (
	"bufio"
	"fmt"
	"os"
)

// OfferSetup does nothing without a terminal (launchd), so Admiral just starts.
func OfferSetup(std IO) (bool, error) {
	in, ok := std.In.(*os.File)
	if !ok || !isTerminal(in) {
		return false, nil
	}
	yes, err := confirm(bufio.NewReader(in), std.Out, "No fleets are set up yet. Run admiral setup first?")
	if err != nil || !yes {
		return false, err
	}
	if err := Setup(nil, std); err != nil {
		fmt.Fprintln(std.Err, "admiral:", err)
	}
	return true, nil
}
