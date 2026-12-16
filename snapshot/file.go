// SPDX-License-Identifier: MPL-2.0

package snapshot

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/rboyer/safeio"
)

// UnverifiedSuffix is the end of the name of a snapshot file that WriteFile did
// not verify yet.
const UnverifiedSuffix = ".unverified"

// WriteFile writes the snapshot in to the file path, with the mode 0600. It
// writes a file with the suffix UnverifiedSuffix first, and reads it back. Only
// a verified snapshot gets the name path.
func WriteFile(in io.Reader, path string) (result error) {
	unverified := path + UnverifiedSuffix
	// The safeio package syncs the file to the disk before it gives the file
	// its name.
	if _, err := safeio.WriteToFile(in, unverified, 0o600); err != nil {
		return fmt.Errorf("writing unverified snapshot file: %w", err)
	}
	defer func() {
		// After a good rename, the file does not exist.
		if rmErr := os.Remove(unverified); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) {
			result = errors.Join(result, fmt.Errorf("removing unverified snapshot file: %w", rmErr))
		}
	}()
	if err := verifyFile(unverified); err != nil {
		return err
	}
	// The safeio package syncs the directory after the rename.
	if err := safeio.Rename(unverified, path); err != nil {
		return fmt.Errorf("renaming %q to %q: %w", unverified, path, err)
	}
	return nil
}

// verifyFile reads the file back and verifies the snapshot in it.
func verifyFile(path string) error {
	f, err := os.Open(path) //nolint:gosec // G304: the operator gives the path of the snapshot file.
	if err != nil {
		return fmt.Errorf("opening snapshot file for verify: %w", err)
	}
	if _, err := Verify(f); err != nil {
		return errors.Join(fmt.Errorf("verifying snapshot file: %w", err), f.Close())
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("closing snapshot file after verify: %w", err)
	}
	return nil
}
