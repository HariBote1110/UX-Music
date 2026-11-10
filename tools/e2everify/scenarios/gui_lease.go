package scenarios

import "context"

// ReadLease GETs a media lease URL over the IPC socket and returns the status and the whole body.
// The GUI scenarios use it to check the bytes the product serves for a dropped file.
func ReadLease(ctx context.Context, sock, leaseURL string) (int, []byte, error) {
	resp, body, err := rawSocketRequest(ctx, sock, "GET", leaseURL, nil)
	if resp == nil {
		return 0, body, err
	}
	return resp.StatusCode, body, err
}
