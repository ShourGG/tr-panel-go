package services

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"terraria-panel/config"
)

// tshockJoinAnnouncements is what TShock adds to its join announcements
// (TShockAPI TShock.OnGreetPlayer, 5.2.4 and 6.2.1):
//   - country: with EnableGeoIP, and only when GeoIP.dat was in TShock's
//     working directory at startup, the broadcast is "{0} ({1}) has joined."
//     instead of "{0} has joined.";
//   - address: with DisplayIPToAdmins, "{0} has joined. IP: {1}" follows.
//
// TShock 5.2.4 leaves both settings off by default, 6.2.1 turns both on, and
// its releases ship GeoIP.dat. TShock writes every setting into config.json
// at startup (FileTools.SetupConfig), so a running room's file has them.
type tshockJoinAnnouncements struct {
	country bool
	address bool
}

// readRoomTShockJoinAnnouncements reads them for a room. A room's TShock runs
// in its own directory, which is also its -configpath.
func readRoomTShockJoinAnnouncements(roomID int) tshockJoinAnnouncements {
	return readTShockJoinAnnouncements(filepath.Join(config.DataDir, "rooms", fmt.Sprintf("room-%d", roomID), "tshock"))
}

// readTShockJoinAnnouncements reads config.json in tshockDir. Nothing is
// assumed when it is missing or cannot be read: names then stay whole, and
// address lines are ignored as possible chat.
func readTShockJoinAnnouncements(tshockDir string) tshockJoinAnnouncements {
	data, err := os.ReadFile(filepath.Join(tshockDir, "config.json"))
	if err != nil {
		return tshockJoinAnnouncements{}
	}
	var snapshot struct {
		Settings struct {
			EnableGeoIP       bool `json:"EnableGeoIP"`
			DisplayIPToAdmins bool `json:"DisplayIPToAdmins"`
		} `json:"Settings"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &snapshot); err != nil {
		return tshockJoinAnnouncements{}
	}
	announcements := tshockJoinAnnouncements{address: snapshot.Settings.DisplayIPToAdmins}
	if snapshot.Settings.EnableGeoIP {
		info, err := os.Stat(filepath.Join(tshockDir, "GeoIP.dat"))
		announcements.country = err == nil && info.Mode().IsRegular()
	}
	return announcements
}

// tshockGeoIPCountryNames is every value TShock prints between the
// parentheses of its GeoIP join line, "{0} ({1}) has joined.": the English
// country names of TShockAPI/DB/GeoIPCountry.cs, where "N/A" stands for an
// address the database does not know (a LAN address, for example). They are
// printed in English whatever the console language is.
var tshockGeoIPCountryNames = []string{
	"N/A", "Asia/Pacific Region", "Europe", "Andorra", "United Arab Emirates",
	"Afghanistan", "Antigua and Barbuda", "Anguilla", "Albania", "Armenia",
	"Netherlands Antilles", "Angola", "Antarctica", "Argentina", "American Samoa",
	"Austria", "Australia", "Aruba", "Azerbaijan", "Bosnia and Herzegovina",
	"Barbados", "Bangladesh", "Belgium", "Burkina Faso", "Bulgaria", "Bahrain",
	"Burundi", "Benin", "Bermuda", "Brunei Darussalam", "Bolivia", "Brazil",
	"Bahamas", "Bhutan", "Bouvet Island", "Botswana", "Belarus", "Belize",
	"Canada", "Cocos (Keeling) Islands", "Congo, The Democratic Republic of the",
	"Central African Republic", "Congo", "Switzerland", "Cote D'Ivoire",
	"Cook Islands", "Chile", "Cameroon", "China", "Colombia", "Costa Rica",
	"Cuba", "Cape Verde", "Christmas Island", "Cyprus", "Czech Republic",
	"Germany", "Djibouti", "Denmark", "Dominica", "Dominican Republic", "Algeria",
	"Ecuador", "Estonia", "Egypt", "Western Sahara", "Eritrea", "Spain",
	"Ethiopia", "Finland", "Fiji", "Falkland Islands (Malvinas)",
	"Micronesia, Federated States of", "Faroe Islands", "France",
	"France, Metropolitan", "Gabon", "United Kingdom", "Grenada", "Georgia",
	"French Guiana", "Ghana", "Gibraltar", "Greenland", "Gambia", "Guinea",
	"Guadeloupe", "Equatorial Guinea", "Greece",
	"South Georgia and the South Sandwich Islands", "Guatemala", "Guam",
	"Guinea-Bissau", "Guyana", "Hong Kong", "Heard Island and McDonald Islands",
	"Honduras", "Croatia", "Haiti", "Hungary", "Indonesia", "Ireland", "Israel",
	"India", "British Indian Ocean Territory", "Iraq",
	"Iran, Islamic Republic of", "Iceland", "Italy", "Jamaica", "Jordan", "Japan",
	"Kenya", "Kyrgyzstan", "Cambodia", "Kiribati", "Comoros",
	"Saint Kitts and Nevis", "Korea, Democratic People's Republic of",
	"Korea, Republic of", "Kuwait", "Cayman Islands", "Kazakstan",
	"Lao People's Democratic Republic", "Lebanon", "Saint Lucia", "Liechtenstein",
	"Sri Lanka", "Liberia", "Lesotho", "Lithuania", "Luxembourg", "Latvia",
	"Libyan Arab Jamahiriya", "Morocco", "Monaco", "Moldova, Republic of",
	"Madagascar", "Marshall Islands", "Macedonia", "Mali", "Myanmar", "Mongolia",
	"Macau", "Northern Mariana Islands", "Martinique", "Mauritania", "Montserrat",
	"Malta", "Mauritius", "Maldives", "Malawi", "Mexico", "Malaysia",
	"Mozambique", "Namibia", "New Caledonia", "Niger", "Norfolk Island",
	"Nigeria", "Nicaragua", "Netherlands", "Norway", "Nepal", "Nauru", "Niue",
	"New Zealand", "Oman", "Panama", "Peru", "French Polynesia",
	"Papua New Guinea", "Philippines", "Pakistan", "Poland",
	"Saint Pierre and Miquelon", "Pitcairn Islands", "Puerto Rico",
	"Palestinian Territory", "Portugal", "Palau", "Paraguay", "Qatar", "Reunion",
	"Romania", "Russian Federation", "Rwanda", "Saudi Arabia", "Solomon Islands",
	"Seychelles", "Sudan", "Sweden", "Singapore", "Saint Helena", "Slovenia",
	"Svalbard and Jan Mayen", "Slovakia", "Sierra Leone", "San Marino", "Senegal",
	"Somalia", "Suriname", "Sao Tome and Principe", "El Salvador",
	"Syrian Arab Republic", "Swaziland", "Turks and Caicos Islands", "Chad",
	"French Southern Territories", "Togo", "Thailand", "Tajikistan", "Tokelau",
	"Turkmenistan", "Tunisia", "Tonga", "Timor-Leste", "Turkey",
	"Trinidad and Tobago", "Tuvalu", "Taiwan", "Tanzania, United Republic of",
	"Ukraine", "Uganda", "United States Minor Outlying Islands", "United States",
	"Uruguay", "Uzbekistan", "Holy See (Vatican City State)",
	"Saint Vincent and the Grenadines", "Venezuela", "Virgin Islands, British",
	"Virgin Islands, U.S.", "Vietnam", "Vanuatu", "Wallis and Futuna", "Samoa",
	"Yemen", "Mayotte", "Serbia", "South Africa", "Zambia", "Montenegro",
	"Zimbabwe", "Anonymous Proxy", "Satellite Provider", "Other", "Aland Islands",
	"Guernsey", "Isle of Man", "Jersey", "Saint Barthelemy", "Saint Martin",
}

var tshockGeoIPCountries = func() map[string]struct{} {
	countries := make(map[string]struct{}, len(tshockGeoIPCountryNames))
	for _, name := range tshockGeoIPCountryNames {
		countries[name] = struct{}{}
	}
	return countries
}()

func isTShockGeoIPCountry(value string) bool {
	_, known := tshockGeoIPCountries[value]
	return known
}
