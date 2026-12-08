//go:build !darwin && !linux && !windows

package main

func archivePasswordNames(bool) ([]string, bool, error) {
	return nil, false, errArchivePasswordStoreUnavailable
}
func readCredential(string, string) (string, error) { return "", errArchivePasswordStoreUnavailable }
func addCredential(string, string, string) error    { return errArchivePasswordStoreUnavailable }
func deleteCredential(string, string) error         { return errArchivePasswordStoreUnavailable }
