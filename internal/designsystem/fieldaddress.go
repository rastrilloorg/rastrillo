package designsystem

import "regexp"

// addressFamily is the Addresses page. field-address has one of its own
// for the reason field-name does: Form has no room left.
func addressFamily() family {
	return family{
		Key:   "addresses",
		Title: "Addresses",
		Blurb: "field-address finds an address as somebody types it, and " +
			"fills in the boxes on the page.",
		Partials: []partialDoc{fieldAddressDoc()},
	}
}

const (
	wholeAddressNote = "Choosing another address replaces the last one. " +
		"A first line with no number in it, such as a business name, " +
		"stays where it is."
	addressPartsNote = "The script finds each box by its autocomplete " +
		"attribute. If the form doesn't offer the address's country, " +
		"the country is left for the person to choose."
)

// fieldAddressDoc is the search over one box and over a box for each
// part. What it draws comes from address.js, so each has its boxes.
func fieldAddressDoc() partialDoc {
	search := func(name string) map[string]any {
		return map[string]any{"Name": name,
			"Suggest": "/address/suggest", "Details": "/address/details"}
	}
	whole := search("ad_whole_search")
	whole["For"] = "ad_whole"
	return partialDoc{
		Name: "field-address",
		Blurb: "Type part of an address, choose one, and the boxes already " +
			"on the page fill in. address.js asks your own server and " +
			"never the address provider, so the page loads no outside " +
			"script. With scripts off the boxes work as they always did, " +
			"and the same fields post. Package addresses is the server's " +
			"half. In these demos, any three letters find the same " +
			"made-up address.",
		Wrap: wrapForm,
		States: []sample{
			{State: "One box for the whole address",
				Note: wholeAddressNote, Data: whole,
				Below: []partialCall{{"field-textarea", map[string]any{
					"Name": "ad_whole", "Label": "Postal address",
					"Hint": "Put your business name on the first line.",
					"Rows": 5, "Dir": "auto"}}}},
			{State: "A box for each part", Note: addressPartsNote,
				Frame: "partial-address-parts",
				Data:  search("ad_parts_search"), Below: addressBoxes()},
		},
	}
}

func addressBoxes() []partialCall {
	var calls []partialCall
	for _, box := range []struct{ name, label, autocomplete string }{
		{"ad_line1", "Address line 1", "address-line1"},
		{"ad_line2", "Address line 2 (optional)", "address-line2"},
		{"ad_city", "City or town", "address-level2"},
		{"ad_region", "State, county or region", "address-level1"},
		{"ad_postcode", "Postcode", "postal-code"},
	} {
		calls = append(calls, partialCall{"field", map[string]any{
			"ID": box.name, "Name": box.name, "Label": box.label,
			"Autocomplete": box.autocomplete, "Dir": "auto"}})
	}
	return append(calls, partialCall{"field-select", map[string]any{
		"ID": "ad_country", "Name": "ad_country", "Label": "Country",
		"Autocomplete": "country", "Options": []map[string]any{
			{"Value": "", "Label": ""},
			{"Value": "IE", "Label": "Ireland"}}}})
}

// sampleAnswers maps the routes a sample's search asks to the file that
// answers them in the preview, as sampleImages does for pictures. The
// tree is static, so every search there finds the same address.
var sampleAnswers = map[string]string{
	"/address/suggest": "sample-address-suggest.json",
	"/address/details": "sample-address-details.json",
}

var searchURL = regexp.MustCompile(
	`(data-rst-address-(?:suggest|details)=")([^"]*)"`)

// answerSearches points a preview's address search at those files.
func answerSearches(mount, markup string) string {
	return searchURL.ReplaceAllStringFunc(markup, func(found string) string {
		parts := searchURL.FindStringSubmatch(found)
		asset, ok := sampleAnswers[parts[2]]
		if !ok {
			return found
		}
		return parts[1] + assetURL(mount, asset) + `"`
	})
}
