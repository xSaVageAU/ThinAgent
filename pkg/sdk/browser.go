package sdk

import (
	"errors"
	"net/url"

	"golang.org/x/sys/windows"
)

// OpenBrowser shows a web page in the user's browser. Only http and https
// addresses are accepted: Windows would open programs and files as well.
func OpenBrowser(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("not a web address")
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, err := windows.UTF16PtrFromString(u.String())
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}
