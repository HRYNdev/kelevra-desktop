//go:build !windows

package tunnel

// UbratOsirotevshie — на других системах Wintun нет: убирать нечего.
func UbratOsirotevshie(imena []string) (ubrany []string, err error) { return nil, nil }
