//go:build !windows || !amd64

package services

import "context"

func (s *ScreenServices) captureDXGI(context.Context, chan<- error) bool {
	return false
}
