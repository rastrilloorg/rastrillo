package addresses

import (
	"regexp"
	"slices"
	"strings"
)

// mostLines is as many as an envelope, and a form, has room for.
const mostLines = 6

// googlePlace is one place as Google describes it: an address as it is
// written there, and the parts it is made of.
type googlePlace struct {
	Formatted  string            `json:"formattedAddress"`
	Components []googleComponent `json:"addressComponents"`
}

type googleComponent struct {
	Long  string   `json:"longText"`
	Short string   `json:"shortText"`
	Types []string `json:"types"`
}

// part is the first component of any of these kinds, tried in order.
func (place googlePlace) part(kinds ...string) (long, short string) {
	for _, kind := range kinds {
		for _, each := range place.Components {
			if slices.Contains(each.Types, kind) && each.Long != "" {
				return strings.TrimSpace(each.Long),
					strings.TrimSpace(each.Short)
			}
		}
	}
	return "", ""
}

// pieces is the written address, split at its commas.
func (place googlePlace) pieces() []string {
	var out []string
	for piece := range strings.SplitSeq(place.Formatted, ",") {
		if piece = strings.TrimSpace(piece); piece != "" {
			out = append(out, piece)
		}
	}
	return out
}

func (place googlePlace) address() Address {
	countryName, country := place.part("country")
	postcode, _ := place.part("postal_code")
	region, code := place.region(country)
	if !shortCode.MatchString(code) {
		code = ""
	}
	line1, line2 := place.street()
	return Address{
		Lines: place.lines(code),
		Line1: line1, Line2: line2,
		City:   place.city(postcode, region),
		Region: region, RegionCode: code,
		Postcode: postcode,
		Country:  countryCode(country), CountryName: countryName,
	}
}

// region is the state, county or province. Britain's first level is
// England, which nobody writes, so its county is what counts. Irish
// addresses keep the county at either level.
func (place googlePlace) region(country string) (long, short string) {
	first, second := "administrative_area_level_1",
		"administrative_area_level_2"
	if country == "GB" {
		return place.part(second)
	}
	return place.part(first, second)
}

// shortCode is a region's as the post writes one: ME, NSW. Google gives
// "County Kerry" the short form "Co. Kerry", which is not a code.
var shortCode = regexp.MustCompile(`^[A-Z]{2,3}$`)

// lines is the written address as an envelope has it, a line for each
// piece. A state goes back on its city's line, and a house number that
// follows its street goes back on the street's.
func (place googlePlace) lines(code string) []string {
	number, _ := place.part("street_number")
	route, routeShort := place.part("route")
	var out []string
	for _, piece := range place.pieces() {
		state := code != "" &&
			(piece == code || strings.HasPrefix(piece, code+" "))
		house := number != "" &&
			(piece == number || strings.HasPrefix(piece, number+" ")) &&
			!mentions(piece, route, routeShort)
		if len(out) > 0 && (state || house) {
			out[len(out)-1] += ", " + piece
			continue
		}
		out = append(out, piece)
	}
	for len(out) > mostLines {
		out[0] += ", " + out[1]
		out = slices.Delete(out, 1, 2)
	}
	return out
}

func mentions(text string, names ...string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		return name != "" && strings.Contains(text, name)
	})
}

// street is the first two lines. A named building keeps its name, on the
// first, and the street goes on the second.
func (place googlePlace) street() (line1, line2 string) {
	building, _ := place.part("premise")
	unit, _ := place.part("subpremise")
	road := place.road()
	switch {
	case building != "" && road != "" && unit != "":
		return unit + ", " + building, road
	case building != "" && road != "":
		return building, road
	case road != "":
		return road, unit
	case building != "":
		return building, unit
	}
	return unit, ""
}

// road is the house number and the street. Which comes first is a
// national habit, read off the written address and not from a table of
// countries: "5 Quay Street", "Hauptstraße 5", "Calle Mayor, 5".
func (place googlePlace) road() string {
	number, _ := place.part("street_number")
	route, routeShort := place.part("route")
	if number == "" || route == "" {
		return route
	}
	pieces := place.pieces()
	for index, piece := range pieces {
		if !mentions(piece, route, routeShort) {
			continue
		}
		if strings.HasSuffix(piece, " "+number) {
			return route + " " + number
		}
		if !strings.Contains(piece, number) && index+1 < len(pieces) &&
			strings.HasPrefix(pieces[index+1], number) {
			return route + ", " + number
		}
		break
	}
	return number + " " + route
}

// city is the smallest settled name the parts give, then the one the
// written address does: "27 Frederick Street, Dublin 2, D02 T254" can
// come with no city among its parts.
func (place googlePlace) city(postcode, region string) string {
	name, _ := place.part("locality", "postal_town",
		"sublocality_level_1", "sublocality")
	if name != "" {
		return name
	}
	if name = place.writtenCity(postcode, region); name != "" {
		return name
	}
	// In America this level is a county, and never a city.
	second, _ := place.part("administrative_area_level_2")
	if second == region || strings.HasSuffix(second, " County") ||
		strings.HasPrefix(second, "County ") {
		return ""
	}
	return second
}

// writtenCity reads the written address from its end: the first piece
// that is not the country, the region or the postcode, unless that is
// already the street.
func (place googlePlace) writtenCity(postcode, region string) string {
	pieces := place.pieces()
	route, routeShort := place.part("route")
	line1, line2 := place.street()
	_, code := place.part("administrative_area_level_1")
	county, countyCode := place.part("administrative_area_level_2")
	for index := len(pieces) - 2; index >= 0; index-- {
		piece := pieces[index]
		if postcode != "" {
			piece = strings.TrimSpace(
				strings.ReplaceAll(piece, postcode, ""))
		}
		if piece == "" || slices.Contains(
			[]string{region, code, county, countyCode}, piece) {
			continue
		}
		if piece == line1 || piece == line2 ||
			mentions(piece, route, routeShort) ||
			index == 0 && line1 != "" {
			return ""
		}
		return piece
	}
	return ""
}
