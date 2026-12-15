//go:build !linux

package takeover

import "errors"

var errHere = errors.New("this only works on the server")

func Sticks() []Stick                               { return nil }
func FromStick(string, string) ([]string, error)    { return nil, errHere }
func FromStickVPN(string, string) (Tunnel, error)   { return Tunnel{}, errHere }
func Open(string, string, func(string) error) error { return errHere }

func LookNext(string) Next   { return Next{Why: "only on Linux"} }
func StartNext(string) error { return errors.New("only on Linux") }
