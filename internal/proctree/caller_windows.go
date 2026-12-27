package proctree

import (
	"errors"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The TOKEN_INFORMATION_CLASS x/sys doesn't name.
const tokenIsAppContainer = 29

// callerTries is how often one request reads the table before it gives up on telling.
const callerTries = 3

// TrustedCaller is whether the process at the client's end of the connection from client to server runs as this
// process's user, outside any sandbox. sure is false when the process couldn't be told.
func TrustedCaller(client, server netip.AddrPort) (trusted, sure bool) {
	for range callerTries {
		if trusted, sure = trustedCallerOnce(client, server); sure {
			break
		}
	}
	return trusted, sure
}

func callerProcess(client, server netip.AddrPort) (TCPRow, bool) {
	rows, err := ownerModuleConnections()
	if err != nil {
		return TCPRow{}, false
	}
	return clientProcess(rows, client, server)
}

func trustedCallerOnce(client, server netip.AddrPort) (trusted, sure bool) {
	row, ok := callerProcess(client, server)
	if !ok {
		return false, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(row.PID))
	if err != nil {
		// A process this one may not even query is not one of its own.
		return false, errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return false, errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer token.Close()
	trusted, err = ownToken(token)
	if err != nil {
		return false, errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	made, err := creation(h)
	if err != nil {
		return false, false
	}
	could, known := couldHaveConnected(uint64(made.HighDateTime)<<32|uint64(made.LowDateTime), row.Connected)
	if !known {
		return false, false
	}
	// The creation time rules out a reuse of the id before the handle was opened, and the handle one after it.
	if again, ok := callerProcess(client, server); !ok || again != row {
		return false, false
	}
	return trusted && could, true
}

func ownToken(token windows.Token) (bool, error) {
	self, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	t, err := readToken(token)
	if err != nil {
		return false, err
	}
	return ownProgram(t, self.User.Sid.String()), nil
}

// Restricted says whether this process runs under a token with restricting SIDs, as a sandbox makes.
func Restricted() bool {
	t, err := readToken(windows.GetCurrentProcessToken())
	return err == nil && t.Restricted
}

func readToken(token windows.Token) (processToken, error) {
	var t processToken
	user, err := token.GetTokenUser()
	if err != nil {
		return t, err
	}
	t.User = user.User.Sid.String()

	// Counted, not IsTokenRestricted, which answers false when it fails too.
	sids, err := tokenInfo(token, windows.TokenRestrictedSids)
	if err != nil {
		return t, err
	}
	t.Restricted = (*windows.Tokengroups)(unsafe.Pointer(&sids[0])).GroupCount > 0

	var container, n uint32
	if err := windows.GetTokenInformation(token, tokenIsAppContainer, (*byte)(unsafe.Pointer(&container)), 4, &n); err != nil {
		return t, err
	}
	t.AppContainer = container != 0

	label, err := tokenInfo(token, windows.TokenIntegrityLevel)
	if err != nil {
		return t, err
	}
	sid := (*windows.Tokenmandatorylabel)(unsafe.Pointer(&label[0])).Label.Sid
	// An integrity SID's level is its last sub-authority.
	t.Integrity = sid.SubAuthority(uint32(sid.SubAuthorityCount()) - 1)
	return t, nil
}

func tokenInfo(token windows.Token, class uint32) ([]byte, error) {
	var n uint32
	err := windows.GetTokenInformation(token, class, nil, 0, &n)
	if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) || n < 4 {
		return nil, errors.Join(errors.New("the token's size is unknown"), err)
	}
	b := make([]byte, n)
	return b, windows.GetTokenInformation(token, class, &b[0], n, &n)
}
