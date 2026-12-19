package browserhub

import "testing"

func TestVncPortFromPorts(t *testing.T) {
	cases := []struct {
		name  string
		ports map[string][]PortBinding
		want  string
	}{
		{
			name: "loopback binding",
			ports: map[string][]PortBinding{
				"5900/tcp":  {{HostIp: "127.0.0.1", HostPort: "5900"}},
				"14444/tcp": {{HostIp: "127.0.0.1", HostPort: "14444"}},
			},
			want: "5900",
		},
		{
			name: "non-loopback HostIp falls back to first non-empty HostPort",
			ports: map[string][]PortBinding{
				"5900/tcp": {{HostIp: "0.0.0.0", HostPort: "15900"}},
			},
			want: "15900",
		},
		{
			name: "prefers 127.0.0.1 over wildcard binding",
			ports: map[string][]PortBinding{
				"5900/tcp": {{HostIp: "0.0.0.0", HostPort: "15900"}, {HostIp: "127.0.0.1", HostPort: "5901"}},
			},
			want: "5901",
		},
		{
			name:  "unpublished port",
			ports: map[string][]PortBinding{"14444/tcp": {{HostIp: "127.0.0.1", HostPort: "14444"}}},
			want:  "",
		},
		{
			name:  "empty bindings",
			ports: map[string][]PortBinding{"5900/tcp": {}},
			want:  "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := VncPortFromPorts(tc.ports); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
