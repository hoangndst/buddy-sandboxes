//go:build !unix

package bootstrap

import "context"

func stopStaleHermesGateway(_ context.Context) {}
