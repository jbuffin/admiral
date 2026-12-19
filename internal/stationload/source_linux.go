package stationload

import "golang.org/x/sys/unix"

// Host is this machine's source, read from /proc.
func Host() Source { return newProcSource("/proc", statfsVolume) }

func statfsVolume(path string) (Volume, error) {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return Volume{}, err
	}
	size := uint64(s.Bsize)
	return Volume{
		FSID:  uint64(uint32(s.Fsid.Val[0])) | uint64(uint32(s.Fsid.Val[1]))<<32,
		Total: s.Blocks * size, Available: s.Bavail * size,
	}, nil
}
