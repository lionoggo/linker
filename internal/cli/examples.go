package cli

// moreExamples are realistic uses of the commands agents and people run
// most, beyond each command's own Example. Help shows them all; linker
// schema lists them under examples. TestExamplesUseRealFlags keeps them
// honest.
var moreExamples = map[string][]string{
	"status":          {"linker status", "linker status --brief"},
	"core start":      {"linker core start --system-proxy", "linker core start --dry-run"},
	"core stop":       {"linker core stop --dry-run", "linker core stop"},
	"mode set":        {"linker mode set --mode rule --dry-run"},
	"node list":       {"linker node list --source manual", "linker node list --q HK --limit 5"},
	"node import":     {"linker node import --file clash.yaml --dry-run", "pbpaste | linker node import --file -"},
	"node remove":     {`linker node remove --name "Old HK" --dry-run`, `linker node remove --name "Old HK" --if-exists`},
	"node test":       {`linker node test --name "HK 01" --name "JP 01"`, "linker node test --group Auto --timeout-ms 3000"},
	"node speed":      {"linker node speed --dry-run", "linker node speed --last"},
	"node locate":     {"linker node locate", `linker node locate --name "JP 01" --force`},
	"node unlock":     {"linker node unlock --group Proxy --target chatgpt --target claude", `linker node unlock --node "US 01" --force`, "linker node unlock --group Proxy --dry-run"},
	"group list":      {"linker group list"},
	"group set":       {`linker group set --name JP --type url-test --use airport --filter "日本|JP"`, "linker group set --name US --type url-test --country US --dry-run"},
	"group select":    {"linker group select --group Proxy --member Auto --dry-run"},
	"group remove":    {"linker group remove --name JP --dry-run", "linker group remove --name JP --if-exists"},
	"sub list":        {"linker sub list"},
	"sub add":         {"linker sub add --name airport --url-file sub.txt --interval 12h --dry-run"},
	"sub update":      {"linker sub update", "linker sub update --name airport"},
	"sub use":         {"linker sub use --name manual", "linker sub use --name all"},
	"sub remove":      {"linker sub remove --name airport --dry-run"},
	"rule list":       {"linker rule list"},
	"rule add":        {`linker rule add --rule "PROCESS-NAME,Cursor,DIRECT" --dry-run`, `linker rule add --rule "DOMAIN-SUFFIX,example.com,REJECT" --until 2026-12-31T23:59:00+08:00`},
	"rule remove":     {`linker rule remove --rule "DOMAIN-SUFFIX,openai.com,US"`, "linker rule remove --index 3 --if-exists"},
	"site list":       {"linker site list"},
	"site route":      {"linker site route --domain chatgpt.com --via US --for 2h", "linker site route --final --via proxy --dry-run"},
	"app list":        {"linker app list"},
	"app route":       {"linker app route --name Zoom --via direct", "linker app route --name Cursor --via auto --for 1h"},
	"route explain":   {"linker route explain --host chatgpt.com --verbose", "linker route explain --host 8.8.8.8 --port 53 --network udp"},
	"request list":    {"linker request list --state failed --limit 20", "linker request list --host openai.com"},
	"temp list":       {"linker temp list"},
	"temp remove":     {"linker temp remove --id 3f2a9c01"},
	"tun on":          {"linker tun on --dry-run", "linker tun on"},
	"sysproxy enable": {"linker sysproxy enable --dry-run"},
	"settings show":   {"linker settings show"},
	"settings set":    {"linker settings set --no-allow-lan --dry-run", "linker settings set --accent sage", "linker settings set --dns-remote https://1.1.1.1/dns-query --dns-remote https://8.8.8.8/dns-query"},
	"dns query":       {"linker dns query --name openai.com --type AAAA"},
	"profile backup":  {"linker profile backup --file linker-backup.yaml --dry-run"},
	"profile restore": {"linker profile restore --file linker-backup.yaml",
		"linker profile restore --apply --preview <id from the first call>"},
	"profile check": {"linker profile check", "linker profile check --file edited.yaml"},
	"update check":  {"linker update check"},
	"node export":   {"linker node export --format links --output nodes.txt --dry-run"},
	"netpolicy set": {"linker netpolicy set --name Office --ssid CorpWiFi --mode direct --dry-run"},
	"stats series":  {"linker stats series --by app --range 7d --top 5"},
	"module add":    {"linker module add --url https://example.com/block-ads.sgmodule --yes --dry-run"},
	"dns host-set":  {"linker dns host-set --name nas.lan --value 192.168.1.20 --dry-run"},
}

// helpGroups order the root help by area: each noun's commands appear
// under the first group that names it.
var helpGroups = []struct {
	Title string
	Nouns []string
}{
	{"See what is happening", []string{"status", "traffic", "performance", "conn", "request", "event", "stats", "app", "device", "network", "net", "log", "diag"}},
	{"Lines and groups", []string{"node", "group", "sub", "override", "unlock"}},
	{"Where traffic goes", []string{"mode", "site", "rule", "rulelist", "ruleset", "route", "temp", "module", "netpolicy", "listener", "subrule", "dns"}},
	{"Turn things on and off", []string{"core", "tun", "sysproxy", "appblock", "gateway", "settings", "notification", "update"}},
	{"The built-in tailnet", []string{"tailscale", "taildrop"}},
	{"The configuration", []string{"profile", "autobackup", "webdav"}},
	{"For agents and setup", []string{"assistant", "schema", "skill", "mcp", "version", "daemon", "helper", "web", "server"}},
}

func addExamples() {
	for _, c := range commands {
		c.Examples = moreExamples[c.name()]
	}
}
