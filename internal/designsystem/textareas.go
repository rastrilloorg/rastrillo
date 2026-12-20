package designsystem

import "amadan.net/rastrillo/rastrillo/rte"

func textAreaDoc() partialDoc {
	return partialDoc{
		Name:  "field-textarea",
		Blurb: "field-text's wrapper around a textarea.",
		Wrap:  wrapForm,
		States: []sample{
			{State: "Bare", Data: map[string]any{
				"Name": "ta_bare", "Label": "Notes", "Rows": 3,
			}},
			{State: "With a hint", Data: map[string]any{
				"Name": "ta_hint", "Label": "Bio", "Rows": 3,
				"Hint": "Shown on your profile.",
			}},
			{State: "With an error", Data: map[string]any{
				"Name": "ta_error", "Label": "Summary", "Rows": 3,
				"Value": "…",
				"Error": "A summary needs at least twenty characters.",
			}},
			{State: "Required", Data: map[string]any{
				"Name": "ta_required", "Label": "Reason for refund",
				"Rows": 3, "Required": true,
			}},
		},
	}
}

// Bind Editor as a variable. An app has a field in Go and cannot
// construct that struct at the call site in a template.
func richTextDoc() partialDoc {
	return partialDoc{
		Name: "rte-field",
		Blurb: "Use for long text that people format, such as posts, " +
			"pages and descriptions. Pass Editor to choose what the " +
			"field allows and whether it stores HTML or Markdown.",
		Wrap: wrapForm,
		States: []sample{
			{State: "Bare", Data: map[string]any{
				"Name": "rte_bare", "Label": "Notes",
				"Rows": 3, "Editor": rte.Field{},
			}, Bind: map[string]string{"Editor": "Editor"},
				Note: "The full editor. It stores HTML."},
			{State: "Markdown, no headings", Data: map[string]any{
				"Name": "rte_markdown", "Label": "Bio", "Rows": 3,
				"Editor": rte.Field{
					Format: rte.Markdown, Off: rte.Heading | rte.Subheading,
				},
			}, Bind: map[string]string{"Editor": "Editor"},
				Note: "Set Format to Markdown, and turn headings off " +
					"with Off. The toolbar drops those buttons, and the " +
					"server turns any heading it receives into a paragraph."},
		},
	}
}
