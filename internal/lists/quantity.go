package lists

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

var knownUnits = map[string]string{
	"lb": "lb", "lbs": "lbs", "pound": "lb", "pounds": "lbs",
	"oz": "oz", "ounce": "oz", "ounces": "oz",
	"g": "g", "gram": "g", "grams": "g",
	"kg": "kg", "kilo": "kg", "kilos": "kg",
	"cup": "cup", "cups": "cups",
	"tbsp": "tbsp", "tbs": "tbsp", "tablespoon": "tbsp", "tablespoons": "tbsp",
	"tsp": "tsp", "teaspoon": "tsp", "teaspoons": "tsp",
	"ml": "ml", "l": "L", "liter": "L", "liters": "L",
	"gal": "gal", "gallon": "gal", "gallons": "gal",
	"qt": "qt", "quart": "qt", "quarts": "qt",
	"pt": "pt", "pint": "pt", "pints": "pt",
	"pack": "pack", "packs": "packs", "pkg": "pkg", "package": "pkg", "packages": "pkg",
	"bag": "bag", "bags": "bags",
	"box": "box", "boxes": "boxes",
	"can": "can", "cans": "cans",
	"bottle": "bottle", "bottles": "bottles",
	"jar": "jar", "jars": "jars",
	"carton": "carton", "cartons": "cartons",
	"loaf": "loaf", "loaves": "loaves",
	"dozen": "dozen", "doz": "dozen",
	"bunch": "bunch", "bunches": "bunches",
	"head": "head", "heads": "heads",
	"clove": "clove", "cloves": "cloves",
	"slice": "slice", "slices": "slices",
	"piece": "piece", "pieces": "pieces", "pcs": "pcs",
	"stick": "stick", "sticks": "sticks",
	"tub": "tub", "tubs": "tubs",
	"roll": "roll", "rolls": "rolls",
	"container": "container", "containers": "containers",
	"case": "case", "cases": "cases",
}

// ParseIngredientLine splits an optional leading quantity (and unit) from an item string.
// Examples:
//   "2 lbs chicken breasts" -> ("2 lbs", "chicken breasts")
//   "1/2 cup sour cream"    -> ("1/2 cup", "sour cream")
//   "3 bell peppers"        -> ("3", "bell peppers")
//   "2x Tortillas"          -> ("2", "Tortillas")
//   "Milk"                  -> ("", "Milk")
func ParseIngredientLine(raw string) (qty string, name string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", ""
	}
	fields := strings.Fields(s)
	if len(fields) < 2 {
		return "", s
	}

	first := strings.TrimSuffix(strings.TrimSuffix(fields[0], "x"), "X")
	if _, ok := parseNumeric(first); !ok {
		return "", s
	}

	// Check for mixed fraction like "1 1/2 cups flour"
	idx := 1
	numStr := first
	if len(fields) >= 3 && strings.Contains(fields[1], "/") {
		if _, ok := parseNumeric(fields[1]); ok {
			numStr = first + " " + fields[1]
			idx = 2
		}
	}

	// Check if next token is a known unit (and there's still an item name after it)
	if idx < len(fields)-1 {
		unitClean := strings.ToLower(strings.TrimRight(fields[idx], ".,"))
		if canonical, ok := knownUnits[unitClean]; ok {
			rest := strings.TrimSpace(strings.Join(fields[idx+1:], " "))
			if rest != "" {
				return numStr + " " + canonical, rest
			}
		}
	}

	rest := strings.TrimSpace(strings.Join(fields[idx:], " "))
	if rest == "" {
		return "", s
	}
	return numStr, rest
}

// parseQtyParts splits a quantity string like "2 lbs" or "1/2 cup" or "3" into (value, unit, ok).
func parseQtyParts(q string) (float64, string, bool) {
	q = strings.TrimSpace(q)
	if q == "" {
		return 1, "", true
	}
	fields := strings.Fields(q)
	first := strings.TrimSuffix(strings.TrimSuffix(fields[0], "x"), "X")
	v, ok := parseNumeric(first)
	if !ok {
		return 0, "", false
	}
	idx := 1
	if len(fields) >= 2 && strings.Contains(fields[1], "/") {
		if frac, fok := parseNumeric(fields[1]); fok {
			v += frac
			idx = 2
		}
	}
	unit := ""
	if idx < len(fields) {
		unit = strings.Join(fields[idx:], " ")
	}
	return v, unit, true
}

func normalizeUnit(u string) string {
	u = strings.ToLower(strings.TrimSpace(strings.TrimRight(u, ".,")))
	switch u {
	case "", "x":
		return ""
	case "lbs", "pound", "pounds":
		return "lb"
	case "ounces":
		return "oz"
	case "grams":
		return "g"
	case "kilos":
		return "kg"
	case "cups":
		return "cup"
	case "gallons", "gallon":
		return "gal"
	case "quarts", "quart":
		return "qt"
	case "pints", "pint":
		return "pt"
	case "packs":
		return "pack"
	case "packages", "package":
		return "pkg"
	case "bags":
		return "bag"
	case "boxes":
		return "box"
	case "cans":
		return "can"
	case "bottles":
		return "bottle"
	case "jars":
		return "jar"
	case "cartons":
		return "carton"
	case "loaves":
		return "loaf"
	case "doz":
		return "dozen"
	case "bunches":
		return "bunch"
	case "heads":
		return "head"
	case "cloves":
		return "clove"
	case "slices":
		return "slice"
	case "pieces":
		return "piece"
	case "sticks":
		return "stick"
	case "tubs":
		return "tub"
	case "rolls":
		return "roll"
	case "containers":
		return "container"
	case "cases":
		return "case"
	default:
		return u
	}
}

func formatQty(v float64, unit string) string {
	if v <= 0 {
		return ""
	}
	var numStr string
	if math.Abs(v-math.Round(v)) < 1e-6 {
		numStr = strconv.Itoa(int(math.Round(v)))
	} else {
		numStr = strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
	}
	unit = strings.TrimSpace(unit)
	if unit == "" {
		return numStr
	}
	return numStr + " " + unit
}

// CombineQuantities merges two quantities for the same item on a shopping list.
func CombineQuantities(existing, added string) string {
	existing = strings.TrimSpace(existing)
	added = strings.TrimSpace(added)

	v1, u1, ok1 := parseQtyParts(existing)
	v2, u2, ok2 := parseQtyParts(added)
	if ok1 && ok2 {
		n1 := normalizeUnit(u1)
		n2 := normalizeUnit(u2)
		if n1 == n2 {
			displayUnit := u1
			if displayUnit == "" {
				displayUnit = u2
			}
			return formatQty(v1+v2, displayUnit)
		}
	}
	if existing == "" {
		return added
	}
	if added == "" {
		return existing
	}
	return existing + " + " + added
}

// StepQuantity increments or decrements an item's quantity by delta (+1 or -1).
func StepQuantity(current string, delta int) string {
	current = strings.TrimSpace(current)
	v, u, ok := parseQtyParts(current)
	if !ok {
		return current
	}
	next := v + float64(delta)
	if next < 1 {
		next = 1
	}
	if u == "" && math.Abs(next-1) < 1e-6 {
		return ""
	}
	return formatQty(next, u)
}

func parseNumeric(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if parts := strings.Split(s, "/"); len(parts) == 2 {
		num, err1 := strconv.ParseFloat(parts[0], 64)
		den, err2 := strconv.ParseFloat(parts[1], 64)
		if err1 == nil && err2 == nil && den > 0 && num > 0 {
			return num / den, true
		}
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}
