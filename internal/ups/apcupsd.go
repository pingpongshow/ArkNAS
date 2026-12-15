package ups

import (
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
)

// PortAPC is where apcupsd listens.
const PortAPC = 3551

// AskAPC reads all values from a computer that runs apcupsd.
func AskAPC(host string, port int) (map[string]string, error) {
	c, err := dial(host, port)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return askAPC(c)
}

// askAPC speaks with it. Everything has two bytes in front that say how long it is, and an
// empty text is the end. http://www.apcupsd.org/manual/manual.html#nis-network-server-protocol
func askAPC(c io.ReadWriter) (map[string]string, error) {
	if _, err := c.Write([]byte("\x00\x06status")); err != nil {
		return nil, err
	}
	out := map[string]string{}
	for range 500 {
		var n [2]byte
		if _, err := io.ReadFull(c, n[:]); err != nil {
			return nil, errors.New("the UPS service ended the connection")
		}
		b := make([]byte, binary.BigEndian.Uint16(n[:]))
		if len(b) == 0 {
			return out, nil
		}
		if _, err := io.ReadFull(c, b); err != nil {
			return nil, errors.New("the UPS service ended the connection")
		}
		if k, v, ok := strings.Cut(string(b), ":"); ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return nil, errors.New("the other computer says something else than apcupsd would")
}

// fromAPC gives the values of apcupsd the names that NUT has for them.
func fromAPC(v map[string]string) (map[string]string, error) {
	if v["STATUS"] == "" {
		return nil, errors.New("the other computer says nothing about a UPS")
	}
	out := map[string]string{"ups.model": v["MODEL"]}
	var status []string
	for _, w := range []struct{ has, is string }{{"ONLINE", "OL"}, {"ONBATT", "OB"}, {"LOWBATT", "LB"}, {"REPLACEBATT", "RB"}, {"SHUTTING DOWN", "FSD"}, {"CAL", "CAL"}} {
		if strings.Contains(v["STATUS"], w.has) {
			status = append(status, w.is)
		}
	}
	if strings.Contains(v["STATUS"], "COMMLOST") {
		return nil, errors.New("the UPS doesn't answer any more")
	}
	if out["ups.status"] = strings.Join(status, " "); len(status) == 0 {
		out["ups.status"] = v["STATUS"]
	}
	for _, x := range []struct {
		from, to string
		by       float64
	}{{"BCHARGE", "battery.charge", 1}, {"TIMELEFT", "battery.runtime", 60}, {"LOADPCT", "ups.load", 1}, {"LINEV", "input.voltage", 1}, {"OUTPUTV", "output.voltage", 1}, {"NOMPOWER", "ups.realpower.nominal", 1}, {"NOMAPNT", "ups.power.nominal", 1}} {
		n, _, _ := strings.Cut(v[x.from], " ") // "100.0 Percent"
		if f, err := strconv.ParseFloat(n, 64); err == nil {
			out[x.to] = strconv.FormatFloat(f*x.by, 'f', -1, 64)
		}
	}
	return out, nil
}
