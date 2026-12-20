package orchestrator

import (
	"context"
	"encoding/json"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/lowkey-cloudpanel/lowkey/services/api/internal/store"
)

// DNSRecord is a detected DNS record for a domain.
type DNSRecord struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
	TTL   uint32 `json:"ttl,omitempty"`
}

// DNSVerification is the result of checking a domain's DNS.
type DNSVerification struct {
	Status   string      `json:"status"` // verified, mismatch, pending
	Records  []DNSRecord `json:"records"`
	Expected []string    `json:"expected"`
	Message  string      `json:"message,omitempty"`
}

// VerifyDomainDNS resolves A/AAAA/CNAME/TXT records and compares them with the
// node's public IP.
func (o *Orchestrator) VerifyDomainDNS(ctx context.Context, dom *store.Domain) DNSVerification {
	res := DNSVerification{Status: "pending", Records: []DNSRecord{}}
	name := strings.ToLower(strings.TrimSpace(dom.Domain))
	if strings.HasPrefix(name, "*.") || strings.Contains(name, "*") {
		res.Status = "pending"
		res.Message = "wildcard domains cannot be verified automatically; point DNS at the node and verify manually"
		return res
	}

	var expected []string
	if dom.NodeID != nil {
		if n, err := o.st.NodeByID(ctx, *dom.NodeID); err == nil && n.PublicIP != "" {
			expected = append(expected, n.PublicIP)
		}
	}
	res.Expected = expected

	rctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	resolver := net.DefaultResolver

	// CNAME chain.
	cname, _ := resolver.LookupCNAME(rctx, name)
	cname = strings.TrimSuffix(cname, ".")
	if cname != "" && !strings.EqualFold(cname, name) {
		res.Records = append(res.Records, DNSRecord{Type: "CNAME", Name: name, Value: cname})
	}

	// A / AAAA on the domain itself and on the CNAME target (if any).
	lookupName := name
	ipAddrs, err := resolver.LookupIPAddr(rctx, lookupName)
	var matched bool
	addIPs := func(owner string, addrs []net.IPAddr) {
		for _, a := range addrs {
			typ := "A"
			if a.IP.To4() == nil {
				typ = "AAAA"
			}
			res.Records = append(res.Records, DNSRecord{Type: typ, Name: owner, Value: a.IP.String()})
			for _, e := range expected {
				if e == a.IP.String() {
					matched = true
				}
			}
		}
	}
	if err == nil {
		addIPs(name, ipAddrs)
	}
	if cname != "" && !strings.EqualFold(cname, name) {
		if ips, err2 := resolver.LookupIPAddr(rctx, cname); err2 == nil {
			// Only add if different owner to avoid duplicates.
			for _, a := range ips {
				typ := "A"
				if a.IP.To4() == nil {
					typ = "AAAA"
				}
				dup := false
				for _, r := range res.Records {
					if r.Type == typ && r.Value == a.IP.String() {
						dup = true
					}
				}
				if !dup {
					res.Records = append(res.Records, DNSRecord{Type: typ, Name: cname, Value: a.IP.String()})
				}
				for _, e := range expected {
					if e == a.IP.String() {
						matched = true
					}
				}
			}
		}
	}

	// TXT records (informational, plus _lowkey verification token).
	if txts, terr := resolver.LookupTXT(rctx, name); terr == nil {
		for _, t := range txts {
			if len(t) > 255 {
				t = t[:255]
			}
			res.Records = append(res.Records, DNSRecord{Type: "TXT", Name: name, Value: t})
		}
	}

	sort.SliceStable(res.Records, func(i, j int) bool {
		if res.Records[i].Type != res.Records[j].Type {
			return res.Records[i].Type < res.Records[j].Type
		}
		return res.Records[i].Value < res.Records[j].Value
	})

	switch {
	case len(expected) == 0:
		res.Status = "pending"
		res.Message = "no target node assigned yet; deploy the application or assign a node first"
	case matched:
		res.Status = "verified"
		res.Message = "domain resolves to the assigned node"
	default:
		res.Status = "mismatch"
		if len(res.Records) == 0 {
			res.Message = "no DNS records found for this domain"
		} else {
			res.Message = "domain does not resolve to the assigned node (" + expected[0] + ")"
		}
	}
	return res
}

// ApplyDNSVerification persists the verification result on the domain.
func (o *Orchestrator) ApplyDNSVerification(ctx context.Context, dom *store.Domain, res DNSVerification) error {
	raw, _ := json.Marshal(res.Records)
	if err := o.st.SetDomainDNS(ctx, dom.ID, res.Status, raw); err != nil {
		return err
	}
	dom.DNSStatus = res.Status
	dom.DNSRecords = raw
	return nil
}

// ExpectedDNSInstructions returns the DNS records an administrator must create.
func ExpectedDNSInstructions(publicIP string, dom store.Domain) []map[string]string {
	if strings.HasPrefix(dom.Domain, "*.") || strings.Contains(dom.Domain, "*") {
		base := strings.TrimPrefix(dom.Domain, "*.")
		if base == "" {
			base = dom.Domain
		}
		return []map[string]string{{"type": "A", "name": dom.Domain, "value": publicIP, "note": "wildcard record"}}
	}
	if dom.UpstreamURL != nil && strings.HasPrefix(*dom.UpstreamURL, "http://") && strings.Contains(*dom.UpstreamURL, ":") {
		// still an A record to the node
	}
	return []map[string]string{{"type": "A", "name": dom.Domain, "value": publicIP}}
}
