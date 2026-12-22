package decoder

/*
#cgo linux,!arm64 CFLAGS: -I/usr/lib/x86_64-linux-gnu/hdf5/serial/include
#cgo linux,arm64 CFLAGS: -I/usr/lib/aarch64-linux-gnu/hdf5/serial/include
#include <hdf5.h>

static herr_t link_legacy_trigger_sum(hid_t group, hid_t dataset) {
	return H5Olink(dataset, group, "bf_sum", H5P_DEFAULT, H5P_DEFAULT);
}
*/
import "C"

import (
	"errors"

	hdf5 "github.com/next-exp/hdf5-go"
)

// hdf5-go does not expose hard links. Keep one dataset and one writer handle
// for both /Trigger/sum and the original /Trigger/bf_sum path.
func linkLegacyTriggerSum(group *hdf5.Group, dataset *hdf5.Dataset) error {
	if C.link_legacy_trigger_sum(C.hid_t(group.ID()), C.hid_t(dataset.ID())) < 0 {
		return errors.New("create /Trigger/bf_sum hard link to /Trigger/sum")
	}
	return nil
}
