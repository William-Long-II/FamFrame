package lists

import "testing"

func TestParseIngredientLine(t *testing.T) {
	cases := []struct {
		in       string
		wantQty  string
		wantName string
	}{
		{"2 lbs chicken breasts", "2 lbs", "chicken breasts"},
		{"1/2 cup sour cream", "1/2 cup", "sour cream"},
		{"3 bell peppers", "3", "bell peppers"},
		{"2x Tortillas", "2", "Tortillas"},
		{"1 dozen eggs", "1 dozen", "eggs"},
		{"Salt & pepper", "", "Salt & pepper"},
		{"Milk", "", "Milk"},
	}
	for _, tc := range cases {
		qty, name := ParseIngredientLine(tc.in)
		if qty != tc.wantQty || name != tc.wantName {
			t.Errorf("ParseIngredientLine(%q) = (%q, %q), want (%q, %q)", tc.in, qty, name, tc.wantQty, tc.wantName)
		}
	}
}

func TestCombineQuantities(t *testing.T) {
	cases := []struct {
		a, b, want string
	}{
		{"", "", "2"},
		{"1", "1", "2"},
		{"1 lb", "2 lbs", "3 lb"},
		{"0.5 cup", "1/2 cup", "1 cup"},
		{"2", "3", "5"},
	}
	for _, tc := range cases {
		got := CombineQuantities(tc.a, tc.b)
		if got != tc.want {
			t.Errorf("CombineQuantities(%q, %q) = %q, want %q", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestStepQuantity(t *testing.T) {
	if got := StepQuantity("", 1); got != "2" {
		t.Errorf("StepQuantity('', +1) = %q, want '2'", got)
	}
	if got := StepQuantity("2", -1); got != "" {
		t.Errorf("StepQuantity('2', -1) = %q, want ''", got)
	}
	if got := StepQuantity("2 lbs", 1); got != "3 lbs" {
		t.Errorf("StepQuantity('2 lbs', +1) = %q, want '3 lbs'", got)
	}
	if got := StepQuantity("1 lb", -1); got != "1 lb" {
		t.Errorf("StepQuantity('1 lb', -1) = %q, want '1 lb'", got)
	}
}
