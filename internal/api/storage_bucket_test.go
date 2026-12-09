package api

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"

	"github.com/rmsz005/pi-tintype/internal/s3"
)

func TestBucketError(t *testing.T) {
	quorum := fmt.Errorf("listing the bucket: %w", &s3.Error{Status: 503, Code: "ServiceUnavailable", Message: "Could not reach quorum of 2"})
	refused := fmt.Errorf("listing the bucket: %w", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")})
	denied := fmt.Errorf("listing the bucket: %w", &s3.Error{Status: 403, Code: "AccessDenied", Message: "no"})
	other := errors.New("too many copies to delete")

	for _, err := range []error{quorum, refused} {
		got := bucketError(err)
		if !strings.HasPrefix(got, unreachable) || !strings.Contains(got, "Details: "+err.Error()) {
			t.Errorf("bucketError(%v) = %q, want the plain text with details", err, got)
		}
	}
	for _, err := range []error{denied, other} {
		if got := bucketError(err); got != err.Error() {
			t.Errorf("bucketError(%v) = %q, want the error as it is", err, got)
		}
	}
}
