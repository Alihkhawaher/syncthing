package main

import (
	"strings"
	"testing"
)

// The cases of Syncthing's own lib/protocol/deviceid_test.go: every spelling
// must give the same canonical ID.
const knownID = "P56IOI7-MZJNU2Y-IQGDREY-DM2MGTI-MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ2"

func TestCheckDeviceIDFormats(t *testing.T) {
	cases := []string{
		"P56IOI-7MZJNU-2IQGDR-EYDM2M-GTMGL3-BXNPQ6-W5BTBB-Z4TJXZ-WICQ",
		"P56IOI-7MZJNU2Y-IQGDR-EYDM2M-GTI-MGL3-BXNPQ6-W5BM-TBB-Z4TJXZ-WICQ2",
		"P56IOI7 MZJNU2I QGDREYD M2MGTMGL 3BXNPQ6W 5BTB BZ4T JXZWICQ",
		"P56IOI7 MZJNU2Y IQGDREY DM2MGTI MGL3BXN PQ6W5BM TBBZ4TJ XZWICQ2",
		"P56IOI7MZJNU2IQGDREYDM2MGTMGL3BXNPQ6W5BTBBZ4TJXZWICQ",
		"p56ioi7mzjnu2iqgdreydm2mgtmgl3bxnpq6w5btbbz4tjxzwicq",
		"P56IOI7MZJNU2YIQGDREYDM2MGTIMGL3BXNPQ6W5BMTBBZ4TJXZWICQ2",
		"P561017MZJNU2YIQGDREYDM2MGTIMGL3BXNPQ6W5BMT88Z4TJXZWICQ2",
		"p56ioi7mzjnu2yiqgdreydm2mgtimgl3bxnpq6w5bmtbbz4tjxzwicq2",
		"p561017mzjnu2yiqgdreydm2mgtimgl3bxnpq6w5bmt88z4tjxzwicq2",
		"  " + knownID + "\r\n", // pasted with white space around it
		strings.Replace(knownID, "-", "\n", 3),
	}
	for i, tc := range cases {
		r := checkDeviceID(tc)
		if !r.OK || r.ID != knownID {
			t.Errorf("#%d %q: ok=%v id=%q msg=%q, want %q", i, tc, r.OK, r.ID, r.Msg, knownID)
		}
	}
}

func TestCheckDeviceIDErrors(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"", ""},
		{"a", "Too short: 1 of 56"},
		{"P56IOI7-MZJNU2Y-IQGDREY", "Too short: 21 of 56"},
		{"P56IOI7MZJNU2IQGDREYDM2MGTMGL3BXNPQ6W5BTBBZ4TJXZWICQCCCC", "A letter is wrong"},
		{"P56IOI7MZJNU2IQGDREYDM2MGTMGL3BXNPQ6W5BTBBZ4TJXZWICQC", "Too short: 53 of 56"},
		{knownID + "A", "Too long: 57"},
		{"P56IOI7-MZJNU2Y-IQGDREY-DM2MGTI-MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ9", "9 can't be in a device ID"},
		{"P56IOI7-MZJNU2Y-IQGDREY-DM2MGTI-MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ!", "can't be in a device ID"},
		// One letter changed in group 3: its check letter (end of group 4) no longer matches.
		{"P56IOI7-MZJNU2Y-IQGDRFY-DM2MGTI-MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ2", "A letter is wrong in group 3 or 4"},
		// The check letter itself mistyped.
		{"P56IOI7-MZJNU2Z-IQGDREY-DM2MGTI-MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ2", "A letter is wrong in group 1 or 2"},
	}
	for _, tc := range cases {
		r := checkDeviceID(tc.in)
		if r.OK {
			t.Errorf("%q: accepted as %q", tc.in, r.ID)
			continue
		}
		if tc.want == "" {
			if !r.Empty {
				t.Errorf("%q: not reported empty", tc.in)
			}
			continue
		}
		if !strings.Contains(r.Msg, tc.want) {
			t.Errorf("%q: msg %q, want it to contain %q", tc.in, r.Msg, tc.want)
		}
	}
}

func TestDeviceIDHelpers(t *testing.T) {
	if !sameDevice(knownID, "p56ioi7mzjnu2iqgdreydm2mgtmgl3bxnpq6w5btbbz4tjxzwicq") {
		t.Error("sameDevice: old and new spelling differ")
	}
	if sameDevice(knownID, demoMyID) {
		t.Error("sameDevice: different IDs equal")
	}
	if got := shortID(knownID); got != "P56IOI7" {
		t.Errorf("shortID = %q", got)
	}
	a, b := idLines(knownID)
	if a != "P56IOI7-MZJNU2Y-IQGDREY-DM2MGTI" || b != "MGL3BXN-PQ6W5BM-TBBZ4TJ-XZWICQ2" {
		t.Errorf("idLines = %q %q", a, b)
	}
	// The made-up demo IDs must pass the check like real ones.
	for _, id := range []string{demoMyID, demoOfficeID, demoNASID, demoLaptopID, demoPhoneID, demoNearbyID, demoStrangeID} {
		if r := checkDeviceID(id); !r.OK || r.ID != id {
			t.Errorf("demo ID %q: %+v", id, r)
		}
	}
}

func TestParseAddresses(t *testing.T) {
	cases := []struct {
		in   string
		want string
		err  bool
	}{
		{"", "dynamic", false},
		{"dynamic", "dynamic", false},
		{"192.0.2.10:22000", "tcp://192.0.2.10:22000", false},
		{"tcp://192.0.2.10:22000, dynamic", "tcp://192.0.2.10:22000 dynamic", false},
		{"quic://host.example:22000 relay://relay.example:22067", "quic://host.example:22000 relay://relay.example:22067", false},
		{"http://192.0.2.10:22000", "", true},
		{"tcp://", "", true},
	}
	for _, tc := range cases {
		got, err := parseAddresses(tc.in)
		if (err != nil) != tc.err {
			t.Errorf("%q: err %v", tc.in, err)
			continue
		}
		if err == nil && strings.Join(got, " ") != tc.want {
			t.Errorf("%q = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestConnKind(t *testing.T) {
	for in, want := range map[string]string{
		"tcp-lan": "LAN (TCP)", "quic-wan": "Internet (QUIC)", "relay-wan": "Relay (through a relay server, slower)", "": "",
	} {
		if got := connKind(in); got != want {
			t.Errorf("connKind(%q) = %q, want %q", in, got, want)
		}
	}
}
