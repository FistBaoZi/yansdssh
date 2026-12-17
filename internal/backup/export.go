// Package backup writes a selected set of password logins as a KeePass database.
package backup

import (
	"bytes"
	"crypto/aes"
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	kdbx "github.com/tobischo/gokeepasslib/v3"
	"github.com/tobischo/gokeepasslib/v3/wrappers"
)

// Entry deliberately excludes key files, passphrases and vault metadata.
type Entry struct {
	Title, Username, Password, URL string
}

// Export only writes encrypted bytes. The caller is responsible for closing
// the destination and publishing it only after all writes succeed.
func Export(w io.Writer, password string, entries []Entry) error {
	if !utf8.ValidString(password) || utf8.RuneCountInString(strings.TrimSpace(password)) < 10 {
		return errors.New("导出密码至少需要 10 个字符，首尾空白不计入长度")
	}
	if len(entries) == 0 {
		return errors.New("请选择要导出的账号")
	}
	if w == nil {
		return errors.New("无法写入导出文件")
	}

	// A fresh KDBX 4 database generates its master seed, KDF salt and inner
	// stream key with crypto/rand. AES uses a 16-byte IV in place of the
	// default ChaCha20 nonce. KDBX encodes Argon2 memory in bytes.
	db := kdbx.NewDatabase(kdbx.WithDatabaseKDBXVersion40())
	h := db.Header.FileHeaders
	h.CipherID = kdbx.CipherAES
	h.EncryptionIV = make([]byte, aes.BlockSize)
	rand.Read(h.EncryptionIV)
	h.KdfParameters.Memory = 64 << 20
	h.KdfParameters.Iterations = 4
	h.KdfParameters.Parallelism = 2
	db.Credentials = kdbx.NewPasswordCredentials(password)
	defer clear(db.Credentials.Passphrase)

	protected := wrappers.NewBoolWrapper(true)
	db.Content.Meta.Generator = "烟神殿SSH"
	db.Content.Meta.DatabaseName = "烟神殿SSH 账号"
	db.Content.Meta.MemoryProtection.ProtectPassword = protected
	root := kdbx.NewGroup()
	root.Name = db.Content.Meta.DatabaseName
	for _, item := range entries {
		entry := kdbx.NewEntry()
		entry.Values = []kdbx.ValueData{
			{Key: "Title", Value: kdbx.V{Content: item.Title}},
			{Key: "UserName", Value: kdbx.V{Content: item.Username}},
			{Key: "Password", Value: kdbx.V{Content: item.Password, Protected: protected}},
			{Key: "URL", Value: kdbx.V{Content: item.URL}},
		}
		root.Entries = append(root.Entries, entry)
	}
	// Replace the library's built-in sample group.
	db.Content.Root.Groups = []kdbx.Group{root}
	if err := db.LockProtectedEntries(); err != nil {
		return errors.New("无法保护导出的密码字段")
	}
	var encrypted bytes.Buffer
	if err := kdbx.NewEncoder(&encrypted).Encode(db); err != nil {
		return errors.New("无法生成 KeePass 加密数据库")
	}
	if _, err := encrypted.WriteTo(w); err != nil {
		return errors.New("无法写入导出文件，请检查可用空间和写入权限")
	}
	return nil
}
