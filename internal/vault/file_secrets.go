package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const CredentialsFile = "credentials.json"

// FileSecrets is shared by the account store and OAuth refresh workers.
// The launcher holds the profile lock across the lifetime of this store.
type FileSecrets struct {
	path string
	mu   sync.Mutex
}

func NewFileSecrets(dir string) *FileSecrets {
	return &FileSecrets{path: filepath.Join(dir, CredentialsFile)}
}

type credential struct {
	Value string `json:"value,omitempty"`
	Env   string `json:"env,omitempty"`
}

var envName = regexp.MustCompile(`^MAILVELL_SECRET_[A-Za-z0-9_]+$`)
var errCredentials = errors.New("credentials.json 凭证格式无效，请检查本地凭证文件")

func passwordKey(id string) bool {
	return strings.HasPrefix(id, "imap:") || strings.HasPrefix(id, "smtp:")
}

func (c credential) resolve() (string, error) {
	if c.Env == "" {
		return c.Value, nil
	}
	v := os.Getenv(c.Env)
	if v == "" {
		return "", fmt.Errorf("环境变量 %s 未设置或为空，请检查运行环境", c.Env)
	}
	return v, nil
}

func passwordInput(input string) (credential, error) {
	if name, ok := strings.CutPrefix(input, "env:"); ok {
		if !envName.MatchString(name) {
			return credential{}, errors.New("请填写有效的凭证变量，如 env:MAILVELL_SECRET_WORK")
		}
		return credential{Env: name}, nil
	}
	return credential{Value: input}, nil
}

// ResolvePassword resolves quick-setup input for verification only. Saving
// must still receive the original reference, never its expanded value.
func (s *FileSecrets) ResolvePassword(input string) (string, error) {
	c, err := passwordInput(input)
	if err != nil {
		return "", err
	}
	return c.resolve()
}

func (s *FileSecrets) read() (map[string]credential, error) {
	values := map[string]credential{}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return values, nil
	}
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&values) != nil || values == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errCredentials
	}
	for id, c := range values {
		if (!passwordKey(id) && !strings.HasPrefix(id, "oauth:")) || (c.Value == "") == (c.Env == "") || (c.Env != "" && (!passwordKey(id) || !envName.MatchString(c.Env))) {
			return nil, errCredentials
		}
	}
	return values, nil
}

func (s *FileSecrets) Get(id string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	values, err := s.read()
	if err != nil {
		return "", err
	}
	c, ok := values[id]
	if !ok {
		return "", errors.New("未找到本地登录凭证，请在账号管理中重新登录")
	}
	return c.resolve()
}

// Set stores opaque values, including rotated tokens and migrated passwords.
// Only explicit password input can create an environment reference.
func (s *FileSecrets) Set(id, value string) error {
	if value == "" || (!passwordKey(id) && !strings.HasPrefix(id, "oauth:")) {
		return errCredentials
	}
	return s.update(id, credential{Value: value})
}

func (s *FileSecrets) SetPassword(id, input string) error {
	if input == "" || !passwordKey(id) {
		return errCredentials
	}
	c, err := passwordInput(input)
	if err != nil {
		return err
	}
	if _, err := c.resolve(); err != nil {
		return err
	}
	return s.update(id, c)
}

func (s *FileSecrets) Delete(id string) error { return s.update(id, credential{}) }

func (s *FileSecrets) update(id string, c credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	values, err := s.read()
	if err != nil {
		return err
	}
	if c == (credential{}) {
		if _, ok := values[id]; !ok {
			return nil
		}
		delete(values, id)
	} else {
		values[id] = c
	}
	b, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	return Plain().WriteFile(s.path, b)
}
