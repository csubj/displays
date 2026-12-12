// Package helm_test renders the displays chart with the helm CLI and checks
// that the rendered config.json passes the service's own config loader, that
// the fixed invariants survive any values, and that cross-field errors fail
// the render. Skipped when helm is not on PATH.
package helm_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/csubj/displays/internal/config"
)

const chart = "displays"

func render(t *testing.T, args ...string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("helm"); err != nil {
		t.Skip("helm not installed")
	}
	cmd := exec.Command("helm", append([]string{"template", "displays", chart, "-n", "displays"}, args...)...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustRender(t *testing.T, args ...string) string {
	t.Helper()
	out, err := render(t, args...)
	if err != nil {
		t.Fatalf("helm template %v: %v\n%s", args, err, out)
	}
	return out
}

// configJSON pulls the config.json block scalar out of the rendered ConfigMap.
func configJSON(t *testing.T, manifests string) string {
	t.Helper()
	_, after, ok := strings.Cut(manifests, "  config.json: |\n")
	if !ok {
		t.Fatal("rendered output has no config.json")
	}
	var b strings.Builder
	for _, line := range strings.Split(after, "\n") {
		if !strings.HasPrefix(line, "    ") && strings.TrimSpace(line) != "" {
			break
		}
		b.WriteString(strings.TrimPrefix(line, "    ") + "\n")
	}
	return b.String()
}

func TestExampleConfigLoads(t *testing.T) {
	out := mustRender(t, "-f", "displays/examples/hcf-values.yaml")
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(configJSON(t, out)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DISPLAYS_API_TOKEN", "")
	t.Setenv(config.TransitKeyEnv, "from-secret")
	cfg, err := config.Load(p)
	if err != nil {
		t.Fatalf("rendered config rejected by internal/config: %v", err)
	}
	if len(cfg.Devices) != 2 || cfg.WeatherIdle == nil || cfg.WeatherIdle.Device != "pixoo-64" ||
		cfg.WeatherIdle.IntervalMinutes != 15 || cfg.WeatherIdle.SpecialChance == nil ||
		*cfg.WeatherIdle.SpecialChance != 0.005 || cfg.WeatherIdle.SpecialMinutes != 30 ||
		cfg.WeatherIdle.Holidays == nil || !*cfg.WeatherIdle.Holidays {
		t.Fatalf("unexpected config %+v", cfg)
	}
	if cfg.PublicBaseURL != "http://displays.hcf" {
		t.Errorf("public_base_url = %q, want http://displays.hcf", cfg.PublicBaseURL)
	}
	home, ok := cfg.BusBoard("home")
	if !ok || home.Device != "pixoo-64" || home.PollSeconds != 30 || len(home.Stops) != 1 ||
		home.Stops[0].ID != "1_22630" || home.Stops[0].Routes[0] != "21" || cfg.Transit.TimeoutSeconds != 10 {
		t.Fatalf("bus board %+v transit %+v", home, cfg.Transit)
	}
	for _, kind := range []string{"kind: ConfigMap", "kind: Deployment", "kind: Service", "kind: Ingress", "kind: NetworkPolicy", "kind: CronJob"} {
		if !strings.Contains(out, kind) {
			t.Errorf("missing %s", kind)
		}
	}
	if strings.Contains(out, "kind: Secret\n") {
		t.Error("chart must not render a Secret")
	}
}

func TestInvariants(t *testing.T) {
	out := mustRender(t, "-f", "displays/examples/hcf-values.yaml")
	for _, want := range []string{
		"replicas: 1", "type: Recreate", "runAsNonRoot: true", "readOnlyRootFilesystem: true",
		"allowPrivilegeEscalation: false", "key: nvidia.com/gpu.present", "optional: true",
		"checksum/config:", "cidr: 192.168.1.225/32", "port: 443",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart lacks %q", want)
		}
	}
}

func TestDefaultsAreNarrow(t *testing.T) {
	out := mustRender(t, "--set", "devices[0].name=p,devices[0].kind=pixoo,devices[0].address=10.0.0.9")
	if strings.Contains(out, "kind: Ingress") {
		t.Error("ingress rendered while disabled")
	}
	if strings.Contains(out, "kind: CronJob") {
		t.Error("brightness CronJobs rendered while brightnessSchedule disabled")
	}
	if strings.Contains(out, "port: 443") || strings.Contains(out, "weather_idle") {
		t.Error("weather egress/config rendered while weatherIdle disabled")
	}
	if strings.Contains(out, "public_base_url") {
		t.Error("public_base_url rendered while publicBaseURL is empty")
	}
}

func TestBusBoardsWithoutWeatherIdle(t *testing.T) {
	out := mustRender(t, "--set", "devices[0].name=p,devices[0].kind=pixoo,devices[0].address=10.0.0.9,"+
		"busBoards[0].name=home,busBoards[0].device=p,busBoards[0].stops[0].id=1_22630,busBoards[0].stops[0].label=X")
	if !strings.Contains(out, "port: 443") {
		t.Error("bus boards need public HTTPS egress even with weatherIdle off")
	}
	if !strings.Contains(out, "name: DISPLAYS_TRANSIT_KEY") || !strings.Contains(out, "name: displays-transit") {
		t.Error("transit key is not passed from the Secret")
	}
	cfgJSON := configJSON(t, out)
	if strings.Contains(cfgJSON, "TRANSIT_KEY") || strings.Contains(cfgJSON, `"key"`) {
		t.Errorf("config.json must not carry the key:\n%s", cfgJSON)
	}
	if strings.Contains(cfgJSON, "weather_idle") {
		t.Error("weather_idle rendered while disabled")
	}
}
func TestBrightnessSchedule(t *testing.T) {
	out := mustRender(t, "--set", "devices[0].name=p,devices[0].kind=pixoo,devices[0].address=10.0.0.9,"+
		"brightnessSchedule.enabled=true,brightnessSchedule.device=p,"+
		"brightnessSchedule.nightStart=21:30,brightnessSchedule.nightEnd=06:15,"+
		"brightnessSchedule.nightPercent=5,brightnessSchedule.dayPercent=90,"+
		"brightnessSchedule.timeZone=America/Los_Angeles")
	for _, want := range []string{
		"name: displays-brightness-night", "name: displays-brightness-day",
		`schedule: "30 21 * * *"`, `schedule: "15 6 * * *"`,
		`timeZone: "America/Los_Angeles"`,
		`-d '{"percent":5}'`, `-d '{"percent":90}'`,
		"http://displays.displays.svc.cluster.local:80/v1/devices/p/brightness",
		"concurrencyPolicy: Forbid", "optional: true",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered chart lacks %q", want)
		}
	}
	// The job pods must stay outside the egress NetworkPolicy, which selects
	// the displayd pods by name+instance: the jobs talk to the Service, not
	// the panel.
	for _, doc := range strings.Split(out, "\n---") {
		if !strings.Contains(doc, "kind: CronJob") {
			continue
		}
		_, jobSpec, _ := strings.Cut(doc, "jobTemplate:")
		if strings.Contains(jobSpec, "app.kubernetes.io/instance") {
			t.Error("CronJob pod labels carry app.kubernetes.io/instance; the egress NetworkPolicy would select them")
		}
	}
	// The schedule is a client of the API, not a displayd feature: config.json
	// must not change with it.
	if strings.Contains(configJSON(t, out), "brightness") {
		t.Error("config.json must not carry the brightness schedule")
	}
}

func TestBrightnessScheduleAnyPanelKind(t *testing.T) {
	// Both drivers implement SetBrightness (Awtrix maps 0-100 onto 0-255), so
	// unlike the weather loop the schedule is not pixoo-only.
	out := mustRender(t, "--set", "devices[0].name=tc,devices[0].kind=awtrix,devices[0].address=10.0.0.8,"+
		"brightnessSchedule.enabled=true,brightnessSchedule.device=tc")
	if !strings.Contains(out, "kind: CronJob") {
		t.Error("brightness schedule refused an awtrix panel")
	}
}

func TestChecksumFollowsConfig(t *testing.T) {
	sum := func(addr string) string {
		out := mustRender(t, "--set", "devices[0].name=p,devices[0].kind=pixoo,devices[0].address="+addr)
		_, after, _ := strings.Cut(out, "checksum/config: ")
		line, _, _ := strings.Cut(after, "\n")
		return line
	}
	if sum("10.0.0.9") == sum("10.0.0.10") {
		t.Error("checksum/config did not change with device address")
	}
}

func TestRejects(t *testing.T) {
	base := "devices[0].name=pixoo,devices[0].kind=pixoo,devices[0].address=10.0.0.9"
	noStops := filepath.Join(t.TempDir(), "no-stops.yaml")
	if err := os.WriteFile(noStops, []byte("busBoards:\n  - name: home\n    device: pixoo\n    stops: []\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]string{
		"no devices":                           {},
		"duplicate device name":                {"--set", base + ",devices[1].name=pixoo,devices[1].kind=awtrix,devices[1].address=10.0.0.8"},
		"is not in devices":                    {"--set", base + ",weatherIdle.enabled=true,weatherIdle.device=ghost,weatherIdle.latitude=47,weatherIdle.longitude=-122"},
		"needs frame uploads":                  {"--set", "devices[0].name=tc,devices[0].kind=awtrix,devices[0].address=10.0.0.9,weatherIdle.enabled=true,weatherIdle.device=tc,weatherIdle.latitude=47,weatherIdle.longitude=-122"},
		"latitude and longitude":               {"--set", base + ",weatherIdle.enabled=true,weatherIdle.device=pixoo"},
		"kind":                                 {"--set", "devices[0].name=x,devices[0].kind=lametric,devices[0].address=10.0.0.9"},
		"specialChance":                        {"--set", base + ",weatherIdle.specialChance=2"},
		"busBoards \"home\": device \"ghost\"": {"--set", base + ",busBoards[0].name=home,busBoards[0].device=ghost,busBoards[0].stops[0].id=s1,busBoards[0].stops[0].label=X"},
		"bus boards need frame uploads": {"--set", base + ",devices[1].name=tc,devices[1].kind=awtrix,devices[1].address=10.0.0.8," +
			"busBoards[0].name=home,busBoards[0].device=tc,busBoards[0].stops[0].id=s1,busBoards[0].stops[0].label=X"},
		"transit.existingSecret":              {"--set", base + ",transit.existingSecret=,busBoards[0].name=home,busBoards[0].device=pixoo,busBoards[0].stops[0].id=s1,busBoards[0].stops[0].label=X"},
		"stops":                               {"--set", base, "-f", noStops}, // wording differs between helm 3 and 4
		"publicBaseURL":                       {"--set", base + ",publicBaseURL=https://displays.hcf"},
		"brightnessSchedule.device \"ghost\"": {"--set", base + ",brightnessSchedule.enabled=true,brightnessSchedule.device=ghost"},
		"nightStart":                          {"--set", base + ",brightnessSchedule.enabled=true,brightnessSchedule.device=pixoo,brightnessSchedule.nightStart=25:00"},
		"nightPercent":                        {"--set", base + ",brightnessSchedule.enabled=true,brightnessSchedule.device=pixoo,brightnessSchedule.nightPercent=101"},
		"must differ":                         {"--set", base + ",brightnessSchedule.enabled=true,brightnessSchedule.device=pixoo,brightnessSchedule.nightStart=07:00"},
	}
	for want, args := range cases {
		out, err := render(t, args...)
		if err == nil {
			t.Errorf("%s: render succeeded", want)
			continue
		}
		msg := want
		if want == "no devices" {
			msg = "at least one panel"
		}
		if !strings.Contains(out, msg) {
			t.Errorf("%s: error does not mention %q:\n%s", want, msg, out)
		}
	}
}
