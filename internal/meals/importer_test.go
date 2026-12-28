package meals

import "testing"

func TestExtractRecipeFromHTML_Graph(t *testing.T) {
	sample := `<!doctype html><html><head>
	<script type="application/ld+json">
	{
		"@context": "https://schema.org",
		"@graph": [
			{"@type": "WebPage", "name": "Blog"},
			{
				"@type": ["Recipe"],
				"name": "Creamy Garlic &amp; Herb Pasta",
				"recipeCategory": ["Dinner", "Main Course"],
				"recipeYield": ["4 servings", "4"],
				"totalTime": "PT35M",
				"recipeIngredient": [
					"1 lb penne pasta",
					"3 cloves garlic, minced",
					"1 cup heavy cream",
					"1/2 cup grated parmesan"
				]
			}
		]
	}
	</script></head><body></body></html>`

	rec, err := ExtractRecipeFromHTML(sample, "https://example.com/pasta")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.Title != "Creamy Garlic & Herb Pasta" {
		t.Fatalf("got title %q", rec.Title)
	}
	if rec.Category != "dinner" {
		t.Fatalf("expected dinner, got %q", rec.Category)
	}
	if rec.Notes != "Yield: 4 servings · Total: 35m" {
		t.Fatalf("unexpected notes %q", rec.Notes)
	}
	if len(rec.Ingredients) != 4 || rec.Ingredients[0] != "1 lb penne pasta" {
		t.Fatalf("unexpected ingredients: %#v", rec.Ingredients)
	}
}

func TestFormatISODuration(t *testing.T) {
	if got := formatISODuration("PT1H15M"); got != "1h 15m" {
		t.Fatalf("expected '1h 15m', got %q", got)
	}
	if got := formatISODuration("PT20M"); got != "20m" {
		t.Fatalf("expected '20m', got %q", got)
	}
}
