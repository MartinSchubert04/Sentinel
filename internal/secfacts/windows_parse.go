package secfacts

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/MartinSchubert04/sentinel/internal/core"
)

// WindowsScript es lo que corre PowerShell en Windows: solo cmdlets que leen. Devuelve un JSON
// con los puertos TCP en escucha (y el proceso), los perfiles del firewall, el estado de
// Defender, si hay un reinicio pendiente por Windows Update y la build.
const WindowsScript = `$ErrorActionPreference='SilentlyContinue'
$names=@{}; Get-Process | ForEach-Object { $names[[int]$_.Id]=$_.ProcessName }
$listen=@(Get-NetTCPConnection -State Listen | ForEach-Object { [pscustomobject]@{a=[string]$_.LocalAddress; p=[int]$_.LocalPort; pid=[int]$_.OwningProcess; n=[string]$names[[int]$_.OwningProcess]} })
$fw=@(Get-NetFirewallProfile | ForEach-Object { [pscustomobject]@{name=[string]$_.Name; enabled=[string]$_.Enabled; inbound=[string]$_.DefaultInboundAction} })
$d=Get-MpComputerStatus
$def=$null; if ($d) { $def=[pscustomobject]@{service=[bool]$d.AMServiceEnabled; av=[bool]$d.AntivirusEnabled; rt=[bool]$d.RealTimeProtectionEnabled; age=[int]$d.AntivirusSignatureAge} }
$reboot=(Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\WindowsUpdate\Auto Update\RebootRequired') -or (Test-Path 'HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Component Based Servicing\RebootPending')
$cv=Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion'
$build=''; if ($cv) { $build=[string]$cv.CurrentBuild + '.' + [string]$cv.UBR; if ($cv.DisplayVersion) { $build=[string]$cv.DisplayVersion + ' (' + $build + ')' } }
[pscustomobject]@{listen=$listen; fw=$fw; def=$def; reboot=[bool]$reboot; build=$build} | ConvertTo-Json -Depth 4 -Compress`

type winOut struct {
	Listen []struct {
		A   string `json:"a"`
		P   int    `json:"p"`
		PID int    `json:"pid"`
		N   string `json:"n"`
	} `json:"listen"`
	FW []struct {
		Name    string `json:"name"`
		Enabled string `json:"enabled"`
		Inbound string `json:"inbound"`
	} `json:"fw"`
	Def *struct {
		Service bool `json:"service"`
		AV      bool `json:"av"`
		RT      bool `json:"rt"`
		Age     int  `json:"age"`
	} `json:"def"`
	Reboot bool   `json:"reboot"`
	Build  string `json:"build"`
}

// ParseWindows completa f con la salida de WindowsScript.
func ParseWindows(out []byte, f *core.SecurityFacts) error {
	var w winOut
	// PowerShell 5 puede empezar con un BOM.
	if err := json.Unmarshal([]byte(strings.TrimPrefix(strings.TrimSpace(string(out)), "\ufeff")), &w); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, l := range w.Listen {
		k := l.A + "|" + strconv.Itoa(l.P)
		if l.P <= 0 || seen[k] {
			continue
		}
		seen[k] = true
		f.Listen = append(f.Listen, core.ListenSock{Proto: "tcp", Addr: l.A, Port: l.P, PID: l.PID, Process: l.N})
	}
	f.ListenSrc = "powershell"
	if len(w.FW) > 0 {
		fw := &core.FirewallFacts{Tool: "windows", Active: true, InputRules: -1}
		block := true
		for _, p := range w.FW {
			en := strings.EqualFold(p.Enabled, "true") || p.Enabled == "1"
			in := p.Inbound
			if in == "" || in == "0" {
				in = "NotConfigured" // vale el de fábrica: bloquear
			}
			fw.Profiles = append(fw.Profiles, core.FirewallProfile{Name: p.Name, Enabled: en, DefaultInbound: in})
			if !en {
				fw.Active = false
			}
			if strings.EqualFold(in, "Allow") {
				block = false
			}
		}
		fw.InputPolicy = "drop"
		if !block {
			fw.InputPolicy = "accept"
		}
		f.Firewall = fw
	}
	if w.Def != nil {
		f.Defender = &core.DefenderFacts{Enabled: w.Def.Service && w.Def.AV, RealTime: w.Def.RT, SignatureAge: w.Def.Age}
	}
	f.Updates = &core.UpdateFacts{Source: "windows", RebootRequired: w.Reboot}
	if w.Build != "" {
		f.Kernel = &core.KernelFacts{Running: w.Build}
	}
	return nil
}
