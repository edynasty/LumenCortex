//go:build !windows

package runtime

import "github.com/edynasty/LumenCortex/internal/repository"

func wp8CheckoutRootIdentity(root string) string { return repository.CheckoutRootIdentity(root) }
