package roaming

import (
	"errors"
	"strings"

	"github.com/danieljoos/wincred"
)

const prefix = "Mailvell:Mailbox:v1:"

func List() ([]string, error) {
	items, err := wincred.FilteredList(prefix + "*")
	var ids []string
	for _, item := range items {
		if id, ok := strings.CutPrefix(item.TargetName, prefix); ok {
			ids = append(ids, id)
		}
	}
	return ids, err
}

func Get(id string) (string, error) {
	item, err := wincred.GetGenericCredential(prefix + id)
	if errors.Is(err, wincred.ErrElementNotFound) {
		return "", ErrMissing
	}
	if err != nil {
		return "", err
	}
	return string(item.CredentialBlob), nil
}

func Set(id, value string) error {
	item := wincred.NewGenericCredential(prefix + id)
	item.Persist = wincred.PersistEnterprise
	item.CredentialBlob = []byte(value)
	return item.Write()
}

func Delete(id string) error {
	err := wincred.NewGenericCredential(prefix + id).Delete()
	if errors.Is(err, wincred.ErrElementNotFound) {
		return nil
	}
	return err
}
