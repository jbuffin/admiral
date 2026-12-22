package launcher

// AdmiralBinary is the file in home that runs Admiral on goos.
func AdmiralBinary(goos, home string) string {
	return ""
}

// linkBinary is LinkBinary for goos; hardlink is os.Link, which Windows cannot do across volumes.
func linkBinary(goos, dir, exe string, hardlink func(oldname, newname string) error) error {
	return nil
}
