package shell

import (
	"testing"

	"vole/internal/i18n"
)

// 顶部菜单栏由 mygo 按它的语言显示：中文界面用 mygo 的简体中文译文，其他语言用英文。
func TestMygoLocale(t *testing.T) {
	for _, c := range []struct {
		lang i18n.Lang
		want string
	}{
		{i18n.ZH, "zh-Hans"},
		{i18n.EN, "en"},
		{i18n.KO, "en"},
	} {
		if got := mygoLocale(c.lang); got != c.want {
			t.Errorf("mygoLocale(%q) = %q, want %q", c.lang, got, c.want)
		}
	}
}
