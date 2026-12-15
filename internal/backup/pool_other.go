//go:build !linux

package backup

import "context"

func (w *work) objects(context.Context, copied, string) int64 { return 0 }

func SumFile(context.Context, string, []byte) (string, error) { return "", elsewhere }
