//go:build !darwin && !windows

package roaming

func List() ([]string, error)    { return nil, ErrUnavailable }
func Get(string) (string, error) { return "", ErrUnavailable }
func Set(string, string) error   { return ErrUnavailable }
func Delete(string) error        { return ErrUnavailable }
