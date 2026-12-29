package account

type SecretStore interface {
	Get(string) (string, error)
	Set(string, string) error
	Delete(string) error
}
