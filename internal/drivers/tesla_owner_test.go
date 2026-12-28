package drivers

import "testing"

func TestFormatShortDanishAddress(t *testing.T) {
	cases := []struct {
		name string
		addr nominatimAddress
		want string
	}{
		{
			name: "vej og husnummer",
			addr: nominatimAddress{Road: "Hovedgaden", HouseNumber: "12", City: "Randers"},
			want: "Hovedgaden 12",
		},
		{
			name: "vej uden husnummer med by",
			addr: nominatimAddress{Road: "Fjordvej", Town: "Aarhus"},
			want: "Fjordvej, Aarhus",
		},
		{
			name: "gaagade med nummer",
			addr: nominatimAddress{Pedestrian: "Torvegade", HouseNumber: "4", City: "Odense"},
			want: "Torvegade 4",
		},
		{
			name: "kun vej",
			addr: nominatimAddress{Road: "Nordhavnsvej"},
			want: "Nordhavnsvej",
		},
		{
			name: "kun forstad eller by",
			addr: nominatimAddress{Suburb: "Midtbyen", Municipality: "Randers"},
			want: "Midtbyen",
		},
		{
			name: "tom adresse",
			addr: nominatimAddress{},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatShortDanishAddress(tc.addr); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
