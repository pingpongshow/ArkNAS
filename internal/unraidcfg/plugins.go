package unraidcfg

type replacement struct{ name, by string }

// replacements covers the 20 plugins promised for version 1.0, plus plugins
// whose job the base system already does. Keys are installer file names.
var replacements = map[string]replacement{
	"tailscale":                   {"Tailscale", "A signed package on the page Plugins"},
	"unassigned.devices":          {"Unassigned Devices", "Built in"},
	"fix.common.problems":         {"Fix Common Problems", "Built-in health checks"},
	"gpustat":                     {"GPU Statistics", "Built-in dashboard tile"},
	"unraid.patch":                {"Unraid Patch", "Not needed: covered by system updates"},
	"appdata.backup":              {"Appdata Backup", "Built-in container backup"},
	"appdata.backup.beta":         {"Appdata Backup", "Built-in container backup"},
	"ca.backup2":                  {"Appdata Backup", "Built-in container backup"},
	"tailscale-preview":           {"Tailscale", "A signed package on the page Plugins"},
	"fanctrlplus2":                {"FanCtrl Plus", "Built-in fan control"},
	"user.scripts":                {"User Scripts", "Built in, with your scripts imported"},
	"unassigned.devices-plus":     {"Unassigned Devices Plus", "Built in"},
	"dynamix.unraid.net":          {"Unraid Connect", "Tailscale or WireGuard, with local alerts"},
	"intel-gpu-top":               {"Intel GPU TOP", "Built in"},
	"unbalanced":                  {"unbalanced", "Built in"},
	"unassigned.devices.preclear": {"Unassigned Devices Preclear", "Built-in disk test and clear"},
	"nvidia-driver":               {"Nvidia Driver", "A signed package on the page Plugins"},
	"compose.manager":             {"Compose Manager", "Built in, with your stacks imported"},
	"ca.update.applications":      {"Auto Update Applications", "Built-in automatic updates"},
	"ca.mover.tuning":             {"Mover Tuning", "Built-in mover rules"},
	"disklocation-master":         {"Disk Location", "Built-in bay map"},
	"disklocation-devel":          {"Disk Location", "Built-in bay map"},
	"tips.and.tweaks":             {"Tips and Tweaks", "Built-in settings"},
	"dynamix.system.temp":         {"Dynamix System Temp", "Built-in temperature readings"},
	"fanctrlplus":                 {"FanCtrl Plus", "Built-in fan control"},
	"community.applications":      {"Community Applications", "Built-in app store"},
}
