package templates

type TimezoneGroup struct {
	Label string
	Zones []string
}

var TimezoneGroups = []TimezoneGroup{
	{
		Label: "Americas",
		Zones: []string{
			"America/New_York",
			"America/Chicago",
			"America/Denver",
			"America/Phoenix",
			"America/Los_Angeles",
			"America/Anchorage",
			"Pacific/Honolulu",
			"America/Toronto",
			"America/Vancouver",
			"America/Halifax",
			"America/St_Johns",
			"America/Mexico_City",
			"America/Bogota",
			"America/Lima",
			"America/Sao_Paulo",
			"America/Argentina/Buenos_Aires",
			"America/Santiago",
		},
	},
	{
		Label: "Europe",
		Zones: []string{
			"Europe/London",
			"Europe/Dublin",
			"Europe/Lisbon",
			"Europe/Paris",
			"Europe/Berlin",
			"Europe/Amsterdam",
			"Europe/Brussels",
			"Europe/Madrid",
			"Europe/Rome",
			"Europe/Zurich",
			"Europe/Vienna",
			"Europe/Stockholm",
			"Europe/Oslo",
			"Europe/Copenhagen",
			"Europe/Warsaw",
			"Europe/Prague",
			"Europe/Helsinki",
			"Europe/Athens",
			"Europe/Bucharest",
			"Europe/Istanbul",
		},
	},
	{
		Label: "Australia & Pacific",
		Zones: []string{
			"Australia/Sydney",
			"Australia/Melbourne",
			"Australia/Brisbane",
			"Australia/Adelaide",
			"Australia/Perth",
			"Pacific/Auckland",
		},
	},
	{
		Label: "Asia",
		Zones: []string{
			"Asia/Dubai",
			"Asia/Kolkata",
			"Asia/Bangkok",
			"Asia/Singapore",
			"Asia/Hong_Kong",
			"Asia/Shanghai",
			"Asia/Taipei",
			"Asia/Seoul",
			"Asia/Tokyo",
			"Asia/Manila",
			"Asia/Jakarta",
			"Asia/Jerusalem",
			"Asia/Riyadh",
		},
	},
	{
		Label: "Africa",
		Zones: []string{
			"Africa/Cairo",
			"Africa/Johannesburg",
			"Africa/Lagos",
			"Africa/Nairobi",
			"Africa/Casablanca",
		},
	},
	{
		Label: "Universal",
		Zones: []string{
			"UTC",
		},
	},
}

func timezoneInGroups(tz string) bool {
	for _, g := range TimezoneGroups {
		for _, z := range g.Zones {
			if z == tz {
				return true
			}
		}
	}
	return false
}
