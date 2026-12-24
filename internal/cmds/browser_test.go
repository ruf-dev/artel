package cmds

import "testing"

func TestBrowserHelpAndMissingName(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		wantErr bool
	}{
		{[]string{"help"}, false}, {[]string{"create", "--help"}, false}, {[]string{"create"}, true}, {[]string{"create", "--bad"}, true},
	} {
		err := Browser(tc.args)
		if (err != nil) != tc.wantErr {
			t.Errorf("Browser(%q) error = %v", tc.args, err)
		}
	}
}
