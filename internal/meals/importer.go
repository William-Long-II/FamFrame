package meals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"famframe/internal/netguard"
)

type ImportedRecipe struct {
	Title       string
	Category    string
	Notes       string
	SourceURL   string
	Ingredients []string
}

var (
	ldJSONRe   = regexp.MustCompile(`(?is)<script[^>]*type=["']application/ld\+json["'][^>]*>(.*?)</script>`)
	htmlTagRe  = regexp.MustCompile(`<[^>]+>`)
	multiSpRe  = regexp.MustCompile(`\s+`)
	isoDurRe   = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?)?$`)
)

// ImportRecipeFromURL fetches a web page safely and extracts schema.org/Recipe JSON-LD metadata.
func ImportRecipeFromURL(ctx context.Context, rawURL string) (*ImportedRecipe, error) {
	rawURL = strings.TrimSpace(rawURL)
	if _, err := netguard.ValidateOutboundURL(rawURL); err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; FamFrame/1.4; +https://github.com/William-Long-II/FamFrame)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	client := netguard.NewSafeHTTPClient(12 * time.Second)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not fetch recipe page: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("recipe site returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("read recipe page: %w", err)
	}

	rec, err := ExtractRecipeFromHTML(string(body), rawURL)
	if err != nil {
		return nil, err
	}
	return rec, nil
}

// ExtractRecipeFromHTML parses schema.org Recipe JSON-LD blocks from an HTML document.
func ExtractRecipeFromHTML(htmlDoc, sourceURL string) (*ImportedRecipe, error) {
	matches := ldJSONRe.FindAllStringSubmatch(htmlDoc, -1)
	for _, m := range matches {
		raw := strings.TrimSpace(m[1])
		if raw == "" {
			continue
		}
		var parsed any
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
			continue
		}
		if obj := findRecipeNode(parsed); obj != nil {
			return mapRecipeNode(obj, sourceURL), nil
		}
	}
	return nil, errors.New("no structured recipe found on that page (try copying the ingredients manually)")
}

func findRecipeNode(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		if isRecipeType(t["@type"]) {
			return t
		}
		if graph, ok := t["@graph"]; ok {
			if found := findRecipeNode(graph); found != nil {
				return found
			}
		}
		if mainEnt, ok := t["mainEntity"]; ok {
			if found := findRecipeNode(mainEnt); found != nil {
				return found
			}
		}
	case []any:
		for _, item := range t {
			if found := findRecipeNode(item); found != nil {
				return found
			}
		}
	}
	return nil
}

func isRecipeType(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.EqualFold(t, "Recipe") || strings.HasSuffix(strings.ToLower(t), "/recipe")
	case []any:
		for _, item := range t {
			if isRecipeType(item) {
				return true
			}
		}
	}
	return false
}

func mapRecipeNode(obj map[string]any, sourceURL string) *ImportedRecipe {
	title := cleanText(asString(obj["name"]))
	if title == "" {
		title = "Imported Recipe"
	}

	var ingredients []string
	switch ing := obj["recipeIngredient"].(type) {
	case []any:
		for _, item := range ing {
			if line := cleanText(asString(item)); line != "" {
				ingredients = append(ingredients, line)
			}
		}
	case string:
		for _, line := range strings.Split(ing, "\n") {
			if c := cleanText(line); c != "" {
				ingredients = append(ingredients, c)
			}
		}
	}

	var noteParts []string
	if y := cleanText(firstString(obj["recipeYield"])); y != "" {
		noteParts = append(noteParts, "Yield: "+y)
	}
	if tt := formatISODuration(asString(obj["totalTime"])); tt != "" {
		noteParts = append(noteParts, "Total: "+tt)
	} else {
		if pt := formatISODuration(asString(obj["prepTime"])); pt != "" {
			noteParts = append(noteParts, "Prep: "+pt)
		}
		if ct := formatISODuration(asString(obj["cookTime"])); ct != "" {
			noteParts = append(noteParts, "Cook: "+ct)
		}
	}

	category := inferRecipeCategory(title, firstString(obj["recipeCategory"]))

	return &ImportedRecipe{
		Title:       title,
		Category:    category,
		Notes:       strings.Join(noteParts, " · "),
		SourceURL:   sourceURL,
		Ingredients: ingredients,
	}
}

func inferRecipeCategory(title, rawCat string) string {
	combined := strings.ToLower(title + " " + rawCat)
	switch {
	case strings.Contains(combined, "breakfast") || strings.Contains(combined, "brunch") ||
		strings.Contains(combined, "pancake") || strings.Contains(combined, "waffle") ||
		strings.Contains(combined, "omelet") || strings.Contains(combined, "oatmeal"):
		return "breakfast"
	case strings.Contains(combined, "lunch") || strings.Contains(combined, "sandwich") ||
		strings.Contains(combined, "wrap") || strings.Contains(combined, "salad"):
		return "lunch"
	case strings.Contains(combined, "snack") || strings.Contains(combined, "dessert") ||
		strings.Contains(combined, "cookie") || strings.Contains(combined, "brownie") ||
		strings.Contains(combined, "muffin") || strings.Contains(combined, "smoothie"):
		return "snack"
	default:
		return "dinner"
	}
}

func formatISODuration(raw string) string {
	m := isoDurRe.FindStringSubmatch(strings.TrimSpace(strings.ToUpper(raw)))
	if m == nil {
		return ""
	}
	var parts []string
	if m[1] != "" && m[1] != "0" {
		parts = append(parts, m[1]+"d")
	}
	if m[2] != "" && m[2] != "0" {
		parts = append(parts, m[2]+"h")
	}
	if m[3] != "" && m[3] != "0" {
		parts = append(parts, m[3]+"m")
	}
	return strings.Join(parts, " ")
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return fmt.Sprintf("%g", t)
	default:
		return ""
	}
}

func firstString(v any) string {
	if s := asString(v); s != "" {
		return s
	}
	if arr, ok := v.([]any); ok && len(arr) > 0 {
		return asString(arr[0])
	}
	return ""
}

func cleanText(s string) string {
	s = html.UnescapeString(s)
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = multiSpRe.ReplaceAllString(strings.TrimSpace(s), " ")
	return s
}
