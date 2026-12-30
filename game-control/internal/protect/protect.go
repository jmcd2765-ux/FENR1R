// Package protect knows which online games ban accounts for simulated input.
package protect

import (
	"os"
	"path/filepath"
	"strings"
)

// Competitive online games whose anti-cheat bans accounts for simulated input.
// Chat control is refused in these no matter what the settings say.
var protected = map[string]string{
	"valorant.exe": "VALORANT", "valorant-win64-shipping.exe": "VALORANT", "league of legends.exe": "League of Legends", "leagueclient.exe": "League of Legends",
	"fortniteclient-win64-shipping.exe": "Fortnite", "r5apex.exe": "Apex Legends", "r5apex_dx12.exe": "Apex Legends", "cs2.exe": "Counter-Strike 2", "csgo.exe": "Counter-Strike",
	"tslgame.exe": "PUBG", "rainbowsix.exe": "Rainbow Six Siege", "rainbowsix_be.exe": "Rainbow Six Siege", "rainbowsix_vulkan.exe": "Rainbow Six Siege", "rainbowsixgame.exe": "Rainbow Six Siege",
	"overwatch.exe": "Overwatch", "cod.exe": "Call of Duty", "modernwarfare.exe": "Call of Duty", "blackopscoldwar.exe": "Call of Duty", "marvel-win64-shipping.exe": "Marvel Rivals",
	"solarlandclient-win64-shipping.exe": "Farlight 84", "portalwars-win64-shipping.exe": "Splitgate", "portalwars2client-win64-shipping.exe": "Splitgate", "rustclient.exe": "Rust",
	"destiny2.exe": "Destiny 2", "escapefromtarkov.exe": "Escape from Tarkov", "genshinimpact.exe": "Genshin Impact", "starrail.exe": "Honkai: Star Rail", "zenlesszonezero.exe": "Zenless Zone Zero",
	"dota2.exe": "Dota 2", "rocketleague.exe": "Rocket League", "deadbydaylight-win64-shipping.exe": "Dead by Daylight", "discovery.exe": "THE FINALS", "huntgame.exe": "Hunt: Showdown",
	"robloxplayerbeta.exe": "Roblox", "wow.exe": "World of Warcraft", "bf2042.exe": "Battlefield 2042", "bf6.exe": "Battlefield 6", "lostark.exe": "Lost Ark", "dayz_x64.exe": "DayZ", "arma3_x64.exe": "Arma 3",
	"ffxiv_dx11.exe": "Final Fantasy XIV", "deadlock.exe": "Deadlock", "smite2-win64-shipping.exe": "SMITE 2", "haloinfinite.exe": "Halo Infinite",
}

// Files and folders that anti-cheat systems install next to a game.
var markers = []string{"EasyAntiCheat", "EasyAntiCheat_EOS_Setup.exe", "start_protected_game.exe", "BattlEye", "BEService.exe", "BEService_x64.exe", "EAAntiCheat.GameServiceLauncher.exe", "EAAntiCheat.Installer.exe", "anticheatexpert", "ACE-Base.sys", "GameGuard", "XIGNCODE", "nProtect", "equ8_conf.json", "PunkBuster", "FaceIt"}

// Protected reports whether a game has anti-cheat, and names the game or system.
func Protected(exe, path string) (string, bool) {
	if n, ok := protected[strings.ToLower(exe)]; ok {
		return n, true
	}
	if path == "" {
		return "", false
	}
	dir := filepath.Dir(path)
	for range 4 { // engines often put the EXE a few folders down
		if len(filepath.VolumeName(dir))+1 >= len(dir) {
			break
		}
		for _, m := range markers {
			if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
				return exe + " (found " + m + ")", true
			}
		}
		up := filepath.Dir(dir)
		if b := strings.ToLower(filepath.Base(up)); b == "common" || b == "steamapps" || strings.HasPrefix(b, "program files") || b == "games" || up == dir {
			break
		}
		dir = up
	}
	return "", false
}
