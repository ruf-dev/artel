package browserhub

import "testing"

func TestValidateWindowSize(t *testing.T) {
	cases := []struct {
		size  string
		valid bool
	}{
		{"1440x900", true}, {"0x10", false}, {"10x0", false}, {"10X20", false}, {"-1x2", false}, {"999999999999999999999999x1", false},
	}
	for _, tc := range cases {
		t.Run(tc.size, func(t *testing.T) {
			_, _, err := ValidateWindowSize(tc.size)
			if (err == nil) != tc.valid {
				t.Errorf("ValidateWindowSize(%q): %v", tc.size, err)
			}
		})
	}
}

func TestMergeBrowserEndpoints(t *testing.T) {
	for _, tc := range []struct {
		secure bool
		want   string
	}{{true, "https://127.0.0.1:1234"}, {false, "http://127.0.0.1:1234"}} {
		c := Container{Secure: tc.secure, NoVncPort: "1234", VncPort: "5678"}
		got := mergeBrowser(c, Settings{}, false)
		if got.NoVncUrl != tc.want || got.NoVncPort != "1234" || got.VncUrl != "vnc://127.0.0.1:5678" {
			t.Errorf("unexpected endpoints: %+v", got)
		}
	}
}

func TestPortFromPorts(t *testing.T) {
	ports := map[string][]PortBinding{"5800/tcp": {{HostIp: "0.0.0.0", HostPort: "123"}, {HostIp: "127.0.0.1", HostPort: "456"}}, "5900/tcp": {{HostPort: "789"}}}
	if got := PortFromPorts(ports, "5800/tcp"); got != "456" {
		t.Errorf("got %q", got)
	}
	if got := PortFromPorts(ports, "123/tcp"); got != "" {
		t.Errorf("got %q", got)
	}
}
