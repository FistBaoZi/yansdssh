package backup

import (
	"bytes"
	kdbx "github.com/tobischo/gokeepasslib/v3"
	"io"
	"testing"
)

func TestExport(t *testing.T) {
	const pwd = "  导出测试密码一二三四  "
	items := []Entry{
		{"临时环境 <中文>", "测试用户甲", "合成的测试口令!<>& ", "ssh://example.invalid:2201"},
		{"测试环境二", "test-user-two", "fake password 2😄", "ssh://[2001:db8::5]:22"},
	}
	var first, second bytes.Buffer
	for _, dst := range []*bytes.Buffer{&first, &second} {
		if err := Export(dst, pwd, items); err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{pwd, items[0].Title, items[0].Username, items[0].Password, items[1].Password, items[1].URL} {
			if bytes.Contains(dst.Bytes(), []byte(s)) {
				t.Fatal("导出文件中出现明文")
			}
		}
	}
	if bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("相同内容的导出复用了加密参数")
	}
	read := func(data []byte, key string) (*kdbx.Database, error) {
		db := kdbx.NewDatabase()
		db.Credentials = kdbx.NewPasswordCredentials(key)
		err := kdbx.NewDecoder(bytes.NewReader(data)).Decode(db)
		return db, err
	}
	if _, err := read(first.Bytes(), "wrong password"); err == nil {
		t.Fatal("错误密码被接受")
	}
	bad := bytes.Clone(first.Bytes())
	bad[len(bad)/2] ^= 1
	if _, err := read(bad, pwd); err == nil {
		t.Fatal("篡改的文件被接受")
	}
	db, err := read(first.Bytes(), pwd)
	if err != nil {
		t.Fatal(err)
	}
	h := db.Header.FileHeaders
	k := h.KdfParameters
	if !db.Header.IsKdbx4() || !bytes.Equal(h.CipherID, kdbx.CipherAES) || k == nil || !bytes.Equal(k.UUID, kdbx.KdfArgon2) || k.Memory < 64<<20 || k.Iterations < 4 || k.Salt == [32]byte{} {
		t.Fatal("数据库缺少必要的加密设置")
	}
	groups := db.Content.Root.Groups
	if len(groups) != 1 || len(groups[0].Entries) != len(items) {
		t.Fatal("导出数量错误")
	}
	for i, entry := range groups[0].Entries {
		p := entry.Get("Password")
		if p == nil || !p.Value.Protected.Bool || p.Value.Content == items[i].Password {
			t.Fatal("未使用密码字段保护")
		}
	}
	if err := db.UnlockProtectedEntries(); err != nil {
		t.Fatal(err)
	}
	for i, entry := range groups[0].Entries {
		got := Entry{entry.GetTitle(), entry.GetContent("UserName"), entry.GetPassword(), entry.GetContent("URL")}
		if got != items[i] || len(entry.Values) != 4 || len(entry.Binaries) != 0 {
			t.Fatal("导出项目内容不符")
		}
	}
}

type shortWriter struct{}

func (shortWriter) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestExportErrors(t *testing.T) {
	items := []Entry{{Title: "测试", Username: "示例", Password: "测试数据"}}
	if Export(io.Discard, "  一二三四五六七八九  ", items) == nil {
		t.Fatal("接受字符数不足的导出密码")
	}
	if Export(io.Discard, "abcdefghijkl", nil) == nil {
		t.Fatal("接受空导出")
	}
	if Export(shortWriter{}, "abcdefghijkl", items) == nil {
		t.Fatal("导出不完整时应报告错误")
	}
}
