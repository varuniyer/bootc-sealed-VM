// Package desecfake serves the deSEC calls that the desec package makes under deSEC's token rules:
// a token with no policy writes every RRset, the most specific policy decides a write, and a token
// older than its max_age authenticates no request.
package desecfake

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// TokenManagementToken is the one secret the fake accepts for token management.
const TokenManagementToken = "management-secret"

// Policy is one RRset policy of a token.
type Policy struct {
	ID        string  `json:"id"`
	Domain    *string `json:"domain"`
	Subname   *string `json:"subname"`
	Type      *string `json:"type"`
	PermWrite bool    `json:"perm_write"`
}

// Token is one token, of which the listing shows the fields with JSON names. MaxAgeSeconds is its
// max_age, which is null while MaxAgeSet is false.
type Token struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	AllowedSubnets []string  `json:"allowed_subnets"`
	Secret         string    `json:"-"`
	Policies       []Policy  `json:"-"`
	Created        time.Time `json:"-"`
	MaxAgeSeconds  float64   `json:"-"`
	MaxAgeSet      bool      `json:"-"`
}

// Server holds the zones, tokens, and records, each RRset under "<subname>.<zone> <type>". Reads
// counts the requests that deSEC's limit on reads covers.
type Server struct {
	Mutex   sync.Mutex
	Zones   []string
	Tokens  []*Token
	Records map[string][]string
	Reads   int
	Patches int
	URL     string
	nextID  int
}

// New starts a fake that holds zones, and stops it when the test ends.
func New(t *testing.T, zones ...string) *Server {
	fake := &Server{Zones: zones, Records: map[string][]string{}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	fake.URL = server.URL
	return fake
}

func (fake *Server) TokensNamed(name string) []*Token {
	fake.Mutex.Lock()
	defer fake.Mutex.Unlock()
	var named []*Token
	for _, token := range fake.Tokens {
		if token.Name == name {
			named = append(named, token)
		}
	}
	return named
}

type rrset struct {
	Subname string   `json:"subname"`
	Type    string   `json:"type"`
	TTL     int      `json:"ttl"`
	Records []string `json:"records"`
}

// maxAgeFormat is the form deSEC documents for max_age, [DD] [[HH:]MM:]ss[.uuuuuu].
var maxAgeFormat = regexp.MustCompile(`^(?:(\d+) )?(?:(?:(\d+):)?(\d+):)?(\d+(?:\.\d{1,6})?)$`)

func (fake *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	fake.Mutex.Lock()
	defer fake.Mutex.Unlock()
	presented := strings.TrimPrefix(request.Header.Get("Authorization"), "Token ")
	path := request.URL.Path
	if strings.HasPrefix(path, "/auth/tokens/") {
		if presented != TokenManagementToken {
			http.Error(writer, "token management needs perm_manage_tokens", http.StatusForbidden)
			return
		}
		parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(path, "/auth/tokens/"), "/"), "/")
		tokenIndex := slices.IndexFunc(fake.Tokens, func(token *Token) bool { return token.ID == parts[0] })
		switch {
		case request.Method == http.MethodGet && parts[0] == "":
			json.NewEncoder(writer).Encode(fake.Tokens)
		case request.Method == http.MethodPost && parts[0] == "":
			// deSEC's Token model defaults an omitted perm_* field to false, an omitted allowed_subnets to
			// every address, and an omitted max_age to null, and its serializer refuses a null
			// allowed_subnets (desec-stack's api/desecapi).
			var fields struct {
				Name           string          `json:"name"`
				AllowedSubnets json.RawMessage `json:"allowed_subnets"`
				MaxAge         *string         `json:"max_age"`
			}
			json.NewDecoder(request.Body).Decode(&fields)
			if string(fields.AllowedSubnets) == "null" {
				http.Error(writer, "allowed_subnets: This field may not be null.", http.StatusBadRequest)
				return
			}
			maxAgeSeconds := 0.0
			if fields.MaxAge != nil {
				// deSEC admits a max_age up to 365,000 days.
				age := maxAgeFormat.FindStringSubmatch(*fields.MaxAge)
				for index, unit := range []float64{86400, 3600, 60, 1} {
					if age != nil {
						// A field that the string omits is empty and counts as zero.
						count, _ := strconv.ParseFloat(age[index+1], 64)
						maxAgeSeconds += count * unit
					}
				}
				if age == nil || maxAgeSeconds > 365000*86400 {
					http.Error(writer, "max_age: Duration has wrong format or lies outside the allowed range.", http.StatusBadRequest)
					return
				}
			}
			fake.nextID++
			token := &Token{ID: fmt.Sprintf("id-%d", fake.nextID), Name: fields.Name, Secret: fmt.Sprintf("token-%d", fake.nextID), AllowedSubnets: []string{"0.0.0.0/0", "::/0"}, Created: time.Now(),
				MaxAgeSeconds: maxAgeSeconds, MaxAgeSet: fields.MaxAge != nil}
			fake.Tokens = append(fake.Tokens, token)
			if fields.AllowedSubnets != nil {
				json.Unmarshal(fields.AllowedSubnets, &token.AllowedSubnets)
			}
			writer.WriteHeader(http.StatusCreated)
			json.NewEncoder(writer).Encode(map[string]string{"id": token.ID, "name": token.Name, "token": token.Secret})
		case request.Method == http.MethodDelete && len(parts) == 1:
			fake.Tokens = slices.DeleteFunc(fake.Tokens, func(token *Token) bool { return token.ID == parts[0] })
			writer.WriteHeader(http.StatusNoContent)
		case request.Method == http.MethodGet && len(parts) == 3 && parts[1] == "policies" && parts[2] == "rrsets" && tokenIndex >= 0:
			json.NewEncoder(writer).Encode(append([]Policy{}, fake.Tokens[tokenIndex].Policies...))
		case request.Method == http.MethodPost && len(parts) == 3 && parts[1] == "policies" && parts[2] == "rrsets":
			var policy Policy
			json.NewDecoder(request.Body).Decode(&policy)
			switch {
			case tokenIndex < 0:
				http.NotFound(writer, request)
			case len(fake.Tokens[tokenIndex].Policies) == 0 && (policy.Domain != nil || policy.Subname != nil || policy.Type != nil):
				http.Error(writer, "the default policy must exist first", http.StatusBadRequest)
			case slices.ContainsFunc(fake.Tokens[tokenIndex].Policies, func(existing Policy) bool {
				same := func(a, b *string) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
				return same(existing.Domain, policy.Domain) && same(existing.Subname, policy.Subname) && same(existing.Type, policy.Type)
			}):
				http.Error(writer, "a policy for this RRset already exists", http.StatusConflict)
			default:
				fake.nextID++
				policy.ID = fmt.Sprintf("policy-%d", fake.nextID)
				fake.Tokens[tokenIndex].Policies = append(fake.Tokens[tokenIndex].Policies, policy)
				writer.WriteHeader(http.StatusCreated)
			}
		default:
			http.NotFound(writer, request)
		}
		return
	}
	tokenIndex := slices.IndexFunc(fake.Tokens, func(token *Token) bool { return token.Secret == presented })
	if tokenIndex < 0 || (fake.Tokens[tokenIndex].MaxAgeSet && time.Since(fake.Tokens[tokenIndex].Created).Seconds() > fake.Tokens[tokenIndex].MaxAgeSeconds) {
		http.Error(writer, "Invalid token.", http.StatusUnauthorized)
		return
	}
	switch {
	case request.Method == http.MethodGet && path == "/domains/":
		fake.Reads++
		zones := []map[string]string{}
		for _, zone := range fake.Zones {
			zones = append(zones, map[string]string{"name": zone})
		}
		json.NewEncoder(writer).Encode(zones)
	case request.Method == http.MethodGet && strings.HasPrefix(path, "/domains/") && strings.HasSuffix(path, "/rrsets/"):
		fake.Reads++
		zone := strings.TrimSuffix(strings.TrimPrefix(path, "/domains/"), "/rrsets/")
		found := []rrset{}
		for key, records := range fake.Records {
			name, qtype, _ := strings.Cut(key, " ")
			subname, inZone := strings.CutSuffix(name, "."+zone)
			// A name below a longer zone of the fake belongs to that zone.
			if inZone && !slices.ContainsFunc(fake.Zones, func(other string) bool {
				return len(other) > len(zone) && (name == "."+other || strings.HasSuffix(name, "."+other))
			}) {
				found = append(found, rrset{Subname: subname, Type: qtype, TTL: 3600, Records: records})
			}
		}
		json.NewEncoder(writer).Encode(found)
	case request.Method == http.MethodPatch && strings.HasPrefix(path, "/domains/") && strings.HasSuffix(path, "/rrsets/"):
		zone := strings.TrimSuffix(strings.TrimPrefix(path, "/domains/"), "/rrsets/")
		var rrsets []rrset
		if err := json.NewDecoder(request.Body).Decode(&rrsets); err != nil {
			http.Error(writer, err.Error(), http.StatusBadRequest)
			return
		}
		for index, written := range rrsets {
			if slices.ContainsFunc(rrsets[:index], func(earlier rrset) bool { return earlier.Subname == written.Subname && earlier.Type == written.Type }) {
				http.Error(writer, "Same subname and type as in position(s) of the request", http.StatusBadRequest)
				return
			}
			// With no policy a token writes every RRset, and otherwise the most specific policy that
			// matches the RRset decides.
			token := fake.Tokens[tokenIndex]
			permitted := len(token.Policies) == 0
			best := -1
			for _, policy := range token.Policies {
				score := 0
				for weight, field := range map[int]*string{4: policy.Domain, 2: policy.Subname, 1: policy.Type} {
					if field != nil {
						score += weight
					}
				}
				if (policy.Domain == nil || *policy.Domain == zone) && (policy.Subname == nil || *policy.Subname == written.Subname) &&
					(policy.Type == nil || *policy.Type == written.Type) && score > best {
					best = score
					permitted = policy.PermWrite
				}
			}
			if !permitted {
				http.Error(writer, "a policy denies "+written.Subname+" "+written.Type, http.StatusForbidden)
				return
			}
			if written.TTL != 3600 || written.Records == nil {
				http.Error(writer, "a TTL other than 3600, or records that are not a list", http.StatusBadRequest)
				return
			}
		}
		for _, written := range rrsets {
			if len(written.Records) == 0 {
				delete(fake.Records, written.Subname+"."+zone+" "+written.Type)
			} else {
				fake.Records[written.Subname+"."+zone+" "+written.Type] = written.Records
			}
		}
		fake.Patches++
	default:
		http.NotFound(writer, request)
	}
}
