package vm

import (
	"context"
	"errors"
	"regexp"
	"strings"

	linux "github.com/goccy/go-linux"
	"github.com/sergeymakinen/go-crypt/sha512"
)

var (
	ErrUsername   = errors.New("实例用户名需为 1–32 位小写字母、数字、短横线或下划线，以字母或下划线开头")
	ErrCredential = errors.New("设置密码需要指定实例用户；密码最多 128 字节，不可包含换行或空字符")
	ErrAccount    = errors.New("无法初始化实例账户，请检查用户名、镜像内的用户管理工具和 chpasswd，或改用 root 且留空密码")
	validUsername = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
)

// InstanceInput is write-only. Neither the secret nor its shadow hash is part
// of Spec, which is also used in the public snapshot. Omission is distinct
// from explicitly restoring image defaults with an empty string.
type InstanceInput struct {
	Spec
	Username *string `json:"username"`
	Password *string `json:"password"`
}

func (s InstanceInput) shadow() (string, error) {
	if s.Username != nil && *s.Username != "" && !validUsername.MatchString(*s.Username) {
		return "", ErrUsername
	}
	if s.Password == nil || *s.Password == "" {
		return "", nil
	}
	secret := *s.Password
	if s.Username == nil || *s.Username == "" || len(secret) > 128 || strings.ContainsAny(secret, "\r\n\x00") {
		return "", ErrCredential
	}
	// SHA-512 crypt is supported by both musl/BusyBox and libxcrypt. A new
	// salt is generated on every change, never on restart.
	return sha512.NewHash(secret, 100000)
}

// go-linux exposes all mounted host files with UID/GID 1000. Use that UID
// without changing host permissions. Ubuntu already ships a UID 1000 user;
// rename it only in the ephemeral guest layer. Never repurpose system users.
const initUser = `set -eu
name=$1
owner=
while IFS=: read -r login unused uid rest; do
  if [ "$login" = "$name" ]; then
    [ "$uid" = 1000 ] || exit 1
    exit 0
  fi
  if [ "$uid" = 1000 ]; then owner=$login; fi
done < /etc/passwd
if [ -n "$owner" ]; then
  usermod -l "$name" -d /workspace -s /bin/sh -- "$owner"
elif command -v useradd >/dev/null; then
  useradd -M -u 1000 -d /workspace -s /bin/sh "$name"
else
  adduser -D -H -u 1000 -h /workspace -s /bin/sh "$name"
fi`

func setupAccount(ctx context.Context, machine *linux.Machine, name, hash string) error {
	if name != "" && name != "root" {
		cmd := machine.Command("/bin/sh", "-c", initUser, "tinybox-init", name)
		cmd.User, cmd.Dir = "0", "/"
		if err := cmd.Run(ctx); err != nil {
			return ErrAccount
		}
	}
	if hash != "" {
		cmd := machine.Command("chpasswd", "-e")
		cmd.User, cmd.Dir = "0", "/"
		cmd.Stdin = strings.NewReader(name + ":" + hash + "\n")
		if err := cmd.Run(ctx); err != nil {
			return ErrAccount
		}
	}
	return nil
}
