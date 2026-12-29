package engine

import (
	"strconv"
	"strings"
)

// words er de danske ord, loggen og selvtjekket bruger for kommandoer og tilstande.
var words = map[string]string{
	"start": "start", "stop": "stop", "authorize": "start", "resume": "start", "restart": "genstart",
	"set_current": "ny strømstyrke", "set_phases": "skift af faser",

	"charge_start": "start ladning", "charge_stop": "stop ladning", "set_charge_limit": "bilens ladegrænse",
	"set_charging_amps": "bilens ladestrøm", "open_charge_port": "åbn ladeporten", "close_charge_port": "luk ladeporten",
	"climate_on": "varme til", "climate_off": "varme fra", "defrost_on": "afrimning til", "defrost_off": "afrimning fra",
	"set_temps": "ny temperatur", "set_temperature": "ny temperatur", "set_climate_keeper": "hold varmen i bilen",
	"set_seat_heater": "sædevarme", "set_auto_seat": "automatisk sædevarme", "set_steering_heater": "ratvarme",
	"steering_heater_on": "ratvarme til", "steering_heater_off": "ratvarme fra", "set_bioweapon": "ekstra luftrensning",
	"set_cabin_overheat": "beskyttelse mod varme", "set_cabin_overheat_temp": "beskyttelse mod varme",
	"lock": "lås", "door_lock": "lås", "unlock": "lås op", "door_unlock": "lås op",
	"open_frunk": "åbn forklappen", "open_trunk": "bagklappen", "actuate_trunk": "bagklappen", "close_trunk": "luk bagklappen",
	"vent_windows": "ruder på klem", "close_windows": "luk ruderne",
	"flash": "blink med lyset", "flash_lights": "blink med lyset", "honk": "dyt", "honk_horn": "dyt", "wake": "væk bilen",
	"remote_start": "kør uden nøgle", "remote_drive": "kør uden nøgle", "sentry_on": "vagt til", "sentry_off": "vagt fra",
	"set_speed_limit": "hastighedsgrænse", "activate_speed_limit": "hastighedsgrænse til", "deactivate_speed_limit": "hastighedsgrænse fra",
	"set_valet": "parkeringsvagt", "set_guest_mode": "gæst i bilen", "set_low_power": "spar på strømmen", "set_accessory_power": "strøm til tilbehør",
	"schedule_software_update": "planlæg bilens opdatering", "cancel_software_update": "aflys bilens opdatering",
	"media_next": "næste nummer", "media_prev": "forrige nummer", "media_toggle": "afspil eller pause",
	"set_volume": "lydstyrke", "volume_up": "lyd op", "volume_down": "lyd ned",

	"smart": "Smart", "price_cap": "Smart med prisgrænse", "now": "Lad nu", "manual": "Styr selv", "off": "Stop", "pause": "Stop",
	"solar": "Smart", "solar_cheapest": "Smart",
	"disconnected": "ingen bil", "connected": "bilen er sat til", "ready": "klar", "charging": "lader", "paused": "holder pause",
	"complete": "færdig", "fault": "fejl", "unknown": "ukendt", "offline": "svarer ikke",
}

// Word oversætter en kode til dansk. Kendes den ikke, vises den uden understregning.
func Word(code string) string {
	if w, ok := words[code]; ok {
		return w
	}
	return strings.ReplaceAll(code, "_", " ")
}

// dk skriver et tal med komma.
func dk(v float64, decimals int) string {
	return strings.Replace(strconv.FormatFloat(v, 'f', decimals, 64), ".", ",", 1)
}

func currencyWord(c string) string {
	if c == "DKK" || c == "" {
		return "kr."
	}
	return c
}
