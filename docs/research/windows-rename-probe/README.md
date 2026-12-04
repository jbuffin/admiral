# Does a POSIX-semantics rename replace a file held open on Windows?

Probe for the build-the-Windows-port map's rename task. `main.go` is built with
`GOOS=windows GOARCH=arm64 go build` (Go 1.26.5) and run by `run.ps1` inside a
`LeastPrivilege` scheduled task on the arm64 VM (Windows 11 build 26300, NTFS,
Medium integrity). Each row writes `state.json` ("old") and `state.json.tmp`
("new"), has a second process hold `state.json` open the given way, then renames
the temp over it.

Holders: `go-os-open` is Go's `os.Open`; `share-rwd` is `CreateFile` with
`FILE_SHARE_READ|WRITE|DELETE`; `share-read-only` shares read only;
`mapped-share-rwd` adds a mapped view; the `pwsh-` rows are .NET
`[IO.File]::Open` with that `FileShare`.

## Results

go=go1.26.5 arch=arm64 fs(C:\Users\jason\renameprobe\work)=NTFS
| holder | method | result | content at target after | target after holder closed |
|---|---|---|---|---|
| none | os.Rename (MoveFileEx REPLACE_EXISTING) | ok (4ms) | new | new; dir=[state.json] |
| none | FileRenameInfoEx REPLACE|POSIX | ok (2ms) | new | new; dir=[state.json] |
| none | FileRenameInfoEx REPLACE only | ok (2ms) | new | new; dir=[state.json] |
| none | os.Root.Rename | ok (2ms) | new | new; dir=[state.json] |
| go-os-open | os.Rename (MoveFileEx REPLACE_EXISTING) | FAIL: rename C:\Users\jason\renameprobe\work\go-os-open-0\state.json.tmp C:\Users\jason\renameprobe\work\go-os-open-0\state.json: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| go-os-open | FileRenameInfoEx REPLACE|POSIX | FAIL: The process cannot access the file because it is being used by another process. (errno 32) (0s) | old | old; dir=[state.json state.json.tmp] |
| go-os-open | FileRenameInfoEx REPLACE only | FAIL: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| go-os-open | os.Root.Rename | FAIL: renameat state.json.tmp state.json: Access is denied. (errno 5) (1ms) | old | old; dir=[state.json state.json.tmp] |
| share-rwd | os.Rename (MoveFileEx REPLACE_EXISTING) | FAIL: rename C:\Users\jason\renameprobe\work\share-rwd-0\state.json.tmp C:\Users\jason\renameprobe\work\share-rwd-0\state.json: Access is denied. (errno 5) (1ms) | old | old; dir=[state.json state.json.tmp] |
| share-rwd | FileRenameInfoEx REPLACE|POSIX | ok (3ms) | new | new; dir=[state.json] |
| share-rwd | FileRenameInfoEx REPLACE only | FAIL: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| share-rwd | os.Root.Rename | ok (2ms) | new | new; dir=[state.json] |
| share-read-only | os.Rename (MoveFileEx REPLACE_EXISTING) | FAIL: rename C:\Users\jason\renameprobe\work\share-read-only-0\state.json.tmp C:\Users\jason\renameprobe\work\share-read-only-0\state.json: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| share-read-only | FileRenameInfoEx REPLACE|POSIX | FAIL: The process cannot access the file because it is being used by another process. (errno 32) (0s) | old | old; dir=[state.json state.json.tmp] |
| share-read-only | FileRenameInfoEx REPLACE only | FAIL: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| share-read-only | os.Root.Rename | FAIL: renameat state.json.tmp state.json: Access is denied. (errno 5) (1ms) | old | old; dir=[state.json state.json.tmp] |
| mapped-share-rwd | os.Rename (MoveFileEx REPLACE_EXISTING) | FAIL: rename C:\Users\jason\renameprobe\work\mapped-share-rwd-0\state.json.tmp C:\Users\jason\renameprobe\work\mapped-share-rwd-0\state.json: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| mapped-share-rwd | FileRenameInfoEx REPLACE|POSIX | ok (3ms) | new | new; dir=[state.json] |
| mapped-share-rwd | FileRenameInfoEx REPLACE only | FAIL: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| mapped-share-rwd | os.Root.Rename | ok (2ms) | new | new; dir=[state.json] |
| pwsh-FileShare.ReadWrite | os.Rename (MoveFileEx REPLACE_EXISTING) | FAIL: rename C:\Users\jason\renameprobe\work\pwsh-FileShare.ReadWrite-0\state.json.tmp C:\Users\jason\renameprobe\work\pwsh-FileShare.ReadWrite-0\state.json: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| pwsh-FileShare.ReadWrite | FileRenameInfoEx REPLACE|POSIX | FAIL: The process cannot access the file because it is being used by another process. (errno 32) (0s) | old | old; dir=[state.json state.json.tmp] |
| pwsh-FileShare.ReadWrite | FileRenameInfoEx REPLACE only | FAIL: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| pwsh-FileShare.ReadWrite | os.Root.Rename | FAIL: renameat state.json.tmp state.json: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| pwsh-FileShare.ReadWriteDelete | os.Rename (MoveFileEx REPLACE_EXISTING) | FAIL: rename C:\Users\jason\renameprobe\work\pwsh-FileShare.ReadWriteDelete-0\state.json.tmp C:\Users\jason\renameprobe\work\pwsh-FileShare.ReadWriteDelete-0\state.json: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| pwsh-FileShare.ReadWriteDelete | FileRenameInfoEx REPLACE|POSIX | ok (0s) | new | new; dir=[state.json] |
| pwsh-FileShare.ReadWriteDelete | FileRenameInfoEx REPLACE only | FAIL: Access is denied. (errno 5) (0s) | old | old; dir=[state.json state.json.tmp] |
| pwsh-FileShare.ReadWriteDelete | os.Root.Rename | ok (0s) | new | new; dir=[state.json] |
