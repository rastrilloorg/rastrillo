package addresses

import (
	"slices"
	"testing"
)

func component(long, short string, kinds ...string) googleComponent {
	return googleComponent{Long: long, Short: short, Types: kinds}
}

func both(name string, kinds ...string) googleComponent {
	return component(name, name, kinds...)
}

var (
	ireland  = component("Ireland", "IE", "country", "political")
	america  = component("United States", "US", "country", "political")
	britain  = component("United Kingdom", "GB", "country", "political")
	dublin   = both("Dublin", "locality", "political")
	coDublin = component("County Dublin", "Co. Dublin",
		"administrative_area_level_1", "political")
)

// places are addresses in the shapes Google writes them, each with a
// way it has gone wrong or could.
var places = []struct {
	why   string
	place googlePlace
	want  Address
}{
	{"an Irish street", googlePlace{
		"5 Quay Street, Galway, H91 X0X0, Ireland",
		[]googleComponent{both("5", "street_number"),
			both("Quay Street", "route"), both("Galway", "locality"),
			component("County Galway", "Co. Galway",
				"administrative_area_level_1"),
			both("H91 X0X0", "postal_code"), ireland}},
		Address{Lines: []string{"5 Quay Street", "Galway", "H91 X0X0",
			"Ireland"}, Line1: "5 Quay Street", City: "Galway",
			Region: "County Galway", Postcode: "H91 X0X0",
			Country: "IE", CountryName: "Ireland"}},
	{"an American state stays on its city's line", googlePlace{
		"1 Main St, Portland, ME 04101, USA",
		[]googleComponent{both("1", "street_number"),
			component("Main Street", "Main St", "route"),
			both("Portland", "locality"),
			component("Maine", "ME", "administrative_area_level_1"),
			both("Cumberland County", "administrative_area_level_2"),
			both("04101", "postal_code"), america}},
		Address{Lines: []string{"1 Main St", "Portland, ME 04101", "USA"},
			Line1: "1 Main Street", City: "Portland", Region: "Maine",
			RegionCode: "ME", Postcode: "04101", Country: "US",
			CountryName: "United States"}},
	{"a flat in Britain, where nobody writes England", googlePlace{
		"Flat 2, 10 High Street, Fakenham NR21 9AA, UK",
		[]googleComponent{both("Flat 2", "subpremise"),
			both("10", "street_number"), both("High Street", "route"),
			both("Fakenham", "postal_town"),
			both("England", "administrative_area_level_1"),
			both("Norfolk", "administrative_area_level_2"),
			both("NR21 9AA", "postal_code"), britain}},
		Address{Lines: []string{"Flat 2", "10 High Street",
			"Fakenham NR21 9AA", "UK"}, Line1: "10 High Street",
			Line2: "Flat 2", City: "Fakenham", Region: "Norfolk",
			Postcode: "NR21 9AA", Country: "GB",
			CountryName: "United Kingdom"}},
	{"a number after its street", googlePlace{
		"Hauptstraße 5, 10115 Berlin, Germany",
		[]googleComponent{both("5", "street_number"),
			both("Hauptstraße", "route"), both("Berlin", "locality"),
			component("Berlin", "BE", "administrative_area_level_1"),
			both("10115", "postal_code"),
			component("Germany", "DE", "country")}},
		Address{Lines: []string{"Hauptstraße 5", "10115 Berlin",
			"Germany"}, Line1: "Hauptstraße 5", City: "Berlin",
			Region: "Berlin", RegionCode: "BE", Postcode: "10115",
			Country: "DE", CountryName: "Germany"}},
	{"a number after a comma", googlePlace{
		"C. Mayor, 5, 28013 Madrid, Spain",
		[]googleComponent{both("5", "street_number"),
			component("Calle Mayor", "C. Mayor", "route"),
			both("Madrid", "locality"),
			component("Comunidad de Madrid", "MD",
				"administrative_area_level_1"),
			both("28013", "postal_code"),
			component("Spain", "ES", "country")}},
		Address{Lines: []string{"C. Mayor, 5", "28013 Madrid", "Spain"},
			Line1: "Calle Mayor, 5", City: "Madrid",
			Region: "Comunidad de Madrid", RegionCode: "MD",
			Postcode: "28013", Country: "ES", CountryName: "Spain"}},
	{"a unit in a named building", googlePlace{
		"Unit 4, Sample Park, 12 East Road, Dublin 3, Ireland",
		[]googleComponent{both("Unit 4", "subpremise"),
			both("Sample Park", "premise"), both("12", "street_number"),
			both("East Road", "route"), dublin, coDublin, ireland}},
		Address{Lines: []string{"Unit 4", "Sample Park", "12 East Road",
			"Dublin 3", "Ireland"}, Line1: "Unit 4, Sample Park",
			Line2: "12 East Road", City: "Dublin",
			Region: "County Dublin", Country: "IE",
			CountryName: "Ireland"}},
	{"a city only the written address names", googlePlace{
		"27 Frederick St, Dublin 2, D02 X0X0, Ireland",
		[]googleComponent{both("27", "street_number"),
			component("Frederick Street", "Frederick St", "route"),
			both("D02 X0X0", "postal_code"), ireland}},
		Address{Lines: []string{"27 Frederick St", "Dublin 2", "D02 X0X0",
			"Ireland"}, Line1: "27 Frederick Street", City: "Dublin 2",
			Postcode: "D02 X0X0", Country: "IE",
			CountryName: "Ireland"}},
	{"a county is not a city", googlePlace{
		"Main Street, Co. Dublin, Ireland",
		[]googleComponent{both("Main Street", "route"),
			component("County Dublin", "Co. Dublin",
				"administrative_area_level_2"), ireland}},
		Address{Lines: []string{"Main Street", "Co. Dublin", "Ireland"},
			Line1: "Main Street", Region: "County Dublin",
			Country: "IE", CountryName: "Ireland"}},
	{"an American county is not a city", googlePlace{
		"Main Street, CA, USA",
		[]googleComponent{both("Main Street", "route"),
			component("California", "CA", "administrative_area_level_1"),
			both("Santa Clara County", "administrative_area_level_2"),
			america}},
		Address{Lines: []string{"Main Street, CA", "USA"},
			Line1: "Main Street", Region: "California", RegionCode: "CA",
			Country: "US", CountryName: "United States"}},
	{"a postcode alone has no street", googlePlace{
		"Dublin 4, D04 X0X0, Ireland",
		[]googleComponent{both("D04 X0X0", "postal_code"), dublin,
			coDublin, ireland}},
		Address{Lines: []string{"Dublin 4", "D04 X0X0", "Ireland"},
			City: "Dublin", Region: "County Dublin",
			Postcode: "D04 X0X0", Country: "IE",
			CountryName: "Ireland"}},
	{"more pieces than lines", googlePlace{
		"One, Two, Three, Four, Five, Six, Seven", nil},
		Address{Lines: []string{"One, Two", "Three", "Four", "Five",
			"Six", "Seven"}}},
	{"a house number the street's own name holds", googlePlace{
		"Calle 10, 1, 28013 Madrid, Spain",
		[]googleComponent{both("1", "street_number"),
			both("Calle 10", "route"), both("Madrid", "locality"),
			both("28013", "postal_code"),
			component("Spain", "ES", "country")}},
		Address{Lines: []string{"Calle 10, 1", "28013 Madrid", "Spain"},
			Line1: "Calle 10, 1", City: "Madrid", Postcode: "28013",
			Country: "ES", CountryName: "Spain"}},
	{"a house number and more after the street", googlePlace{
		"Calle Mayor 5 bajo, 28013 Madrid, Spain",
		[]googleComponent{both("5", "street_number"),
			both("Calle Mayor", "route"), both("Madrid", "locality"),
			both("28013", "postal_code"),
			component("Spain", "ES", "country")}},
		Address{Lines: []string{"Calle Mayor 5 bajo", "28013 Madrid",
			"Spain"}, Line1: "Calle Mayor 5", City: "Madrid",
			Postcode: "28013", Country: "ES", CountryName: "Spain"}},
	{"a British village and the town its post goes through", googlePlace{
		"10 High St, Sampleton, Fakenham NR21 9AA, UK",
		[]googleComponent{both("10", "street_number"),
			component("High Street", "High St", "route"),
			both("Sampleton", "locality"),
			both("Fakenham", "postal_town"),
			both("Norfolk", "administrative_area_level_2"),
			both("NR21 9AA", "postal_code"), britain}},
		Address{Lines: []string{"10 High St", "Sampleton",
			"Fakenham NR21 9AA", "UK"}, Line1: "10 High Street",
			City: "Fakenham", Region: "Norfolk", Postcode: "NR21 9AA",
			Country: "GB", CountryName: "United Kingdom"}},
	{"an American ZIP+4", googlePlace{
		"1 Main St, Portland, ME 04101, USA",
		[]googleComponent{both("1", "street_number"),
			component("Main Street", "Main St", "route"),
			both("Portland", "locality"),
			component("Maine", "ME", "administrative_area_level_1"),
			both("04101", "postal_code"),
			both("1234", "postal_code_suffix"), america}},
		Address{Lines: []string{"1 Main St", "Portland, ME 04101", "USA"},
			Line1: "1 Main Street", City: "Portland", Region: "Maine",
			RegionCode: "ME", Postcode: "04101-1234", Country: "US",
			CountryName: "United States"}},
	{"a province in its own language is not a city", googlePlace{
		"Via Roma, Italia",
		[]googleComponent{both("Via Roma", "route"),
			component("Provincia di Parma", "PR",
				"administrative_area_level_2"),
			component("Italia", "IT", "country")}},
		Address{Lines: []string{"Via Roma", "Italia"}, Line1: "Via Roma",
			Region: "Provincia di Parma", RegionCode: "PR",
			Country: "IT", CountryName: "Italia"}},
	{"a building is not a city", googlePlace{
		"Main Street, Sample House, Ireland",
		[]googleComponent{both("Main Street", "route"),
			both("Sample House", "premise"), ireland}},
		Address{Lines: []string{"Main Street", "Sample House", "Ireland"},
			Line1: "Sample House", Line2: "Main Street", Country: "IE",
			CountryName: "Ireland"}},
	{"a house number is not a city", googlePlace{
		"Calle Mayor, 5, Spain",
		[]googleComponent{both("Calle Mayor", "route"),
			both("5", "street_number"),
			component("Spain", "ES", "country")}},
		Address{Lines: []string{"Calle Mayor, 5", "Spain"},
			Line1: "Calle Mayor, 5", Country: "ES", CountryName: "Spain"}},
	{"a place with no street says no city", googlePlace{
		"Sample Park, Somewhere, Ireland", []googleComponent{ireland}},
		Address{Lines: []string{"Sample Park", "Somewhere", "Ireland"},
			Country: "IE", CountryName: "Ireland"}},
	{"nothing", googlePlace{}, Address{}},
}

func TestAPlaceBecomesAnAddress(t *testing.T) {
	for _, row := range places {
		t.Run(row.why, func(t *testing.T) {
			got := row.place.address()
			if !slices.Equal(got.Lines, row.want.Lines) {
				t.Errorf("lines are %q, want %q", got.Lines,
					row.want.Lines)
			}
			got.Lines, row.want.Lines = nil, nil
			if !same(got, row.want) {
				t.Errorf("got  %+v\nwant %+v", got, row.want)
			}
		})
	}
}

func same(one, other Address) bool {
	return one.Line1 == other.Line1 && one.Line2 == other.Line2 &&
		one.City == other.City && one.Region == other.Region &&
		one.RegionCode == other.RegionCode &&
		one.Postcode == other.Postcode &&
		one.Country == other.Country &&
		one.CountryName == other.CountryName
}
