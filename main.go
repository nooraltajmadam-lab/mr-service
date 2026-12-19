package main

import (
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed index.html catalog.js icon-512.png icon-192.png
var assets embed.FS

type User struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Login   string `json:"login"`
	Salt    string `json:"salt"`
	Hash    string `json:"hash"`
	Role    string `json:"role"`
	Status  string `json:"status"`
	Created string `json:"created"`
}
type Note struct {
	At   string `json:"at"`
	By   string `json:"by"`
	Text string `json:"text"`
	Kind string `json:"kind"`
}
type JobPart struct {
	Name string  `json:"name"`
	Qty  int     `json:"qty"`
	Cost float64 `json:"cost"`
}
type Job struct {
	ID            string            `json:"id"`
	Number        int               `json:"number"`
	Customer      string            `json:"customer"`
	Mobile        string            `json:"mobile"`
	IMEI          string            `json:"imei"`
	Brand         string            `json:"brand"`
	Model         string            `json:"model"`
	Color         string            `json:"color"`
	QC            map[string]string `json:"qc"`
	Complaint     string            `json:"complaint"`
	TechID        string            `json:"techId"`
	Status        string            `json:"status"`
	Estimate      float64           `json:"estimate"`
	Final         float64           `json:"final"`
	Paid          float64           `json:"paid"`
	Warranty      string            `json:"warranty"`
	Created       string            `json:"created"`
	DeliveredAt   string            `json:"deliveredAt"`
	Notes         []Note            `json:"notes"`
	Parts         []JobPart         `json:"parts"`
	ClosedByAdmin bool              `json:"closedByAdmin"`
	NoSpareParts  bool              `json:"noSpareParts"`
	DeviceType    string            `json:"deviceType"`
	Photos        []string          `json:"photos"`
	TechQC        map[string]string `json:"techQc"`
	TechQCBy      string            `json:"techQcBy"`
	TechQCAt      string            `json:"techQcAt"`
}
type Part struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Stock int     `json:"stock"`
	Cost  float64 `json:"cost"`
}
type Money struct {
	ID     string  `json:"id"`
	Date   string  `json:"date"`
	Kind   string  `json:"kind"`
	Desc   string  `json:"desc"`
	Amount float64 `json:"amount"`
	Qty    int     `json:"qty"`
}
type Custom struct {
	Brands []string            `json:"brands"`
	Models map[string][]string `json:"models"`
	Colors map[string][]string `json:"colors"`
}
type DB struct {
	Shop      string  `json:"shop"`
	Currency  string  `json:"currency"`
	Users     []User  `json:"users"`
	Jobs      []Job   `json:"jobs"`
	Parts     []Part  `json:"parts"`
	Purchases []Money `json:"purchases"`
	Expenses  []Money `json:"expenses"`
	Incomes   []Money `json:"incomes"`
	Custom    Custom  `json:"custom"`
	NextJob   int     `json:"nextJob"`
	Seq       int     `json:"seq"`
}

var (
	mu       sync.Mutex
	db       DB
	dataDir  string
	dataFile string
	sessions = map[string]string{}
)

func id(prefix string) string {
	db.Seq++
	return fmt.Sprintf("%s%d-%d", prefix, time.Now().Unix(), db.Seq)
}
func now() string          { return time.Now().Format("2006-01-02 15:04") }
func today() string        { return time.Now().Format("2006-01-02") }
func randHex(n int) string { b := make([]byte, n); rand.Read(b); return hex.EncodeToString(b) }
func hashPass(salt, pass string) string {
	h := sha256.Sum256([]byte(salt + "|" + pass))
	return hex.EncodeToString(h[:])
}

const passwordRuleMsg = "Password must be at least 8 characters and include a number and a symbol (like @ # $)."

func validPassword(p string) bool {
	if len(p) < 8 {
		return false
	}
	hasDigit, hasSymbol := false, false
	for _, c := range p {
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
		case c != ' ':
			hasSymbol = true
		}
	}
	return hasDigit && hasSymbol
}

func saveLocked() error {
	b, err := json.MarshalIndent(db, "", " ")
	if err != nil {
		return err
	}
	tmp := dataFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0644); err != nil {
		return err
	}
	return os.Rename(tmp, dataFile)
}
func backupDaily() {
	dir := filepath.Join(dataDir, "backups")
	os.MkdirAll(dir, 0755)
	dst := filepath.Join(dir, "backup-"+today()+".json")
	b, err := os.ReadFile(dataFile)
	if err == nil {
		os.WriteFile(dst, b, 0644)
	}
	// keep last 14 backups
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "backup-") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for len(names) > 14 {
		os.Remove(filepath.Join(dir, names[0]))
		names = names[1:]
	}
}
func loadDB() {
	exe, _ := os.Executable()
	base := filepath.Dir(exe)
	// When run via `go run`, exe is in temp; allow env override for testing
	if v := os.Getenv("MRSERVICER_HOME"); v != "" {
		base = v
	}
	if v := os.Getenv("DATA_DIR"); v != "" {
		dataDir = v // website hosting: persistent volume path
	} else {
		dataDir = filepath.Join(base, "MrServicerData")
	}
	os.MkdirAll(filepath.Join(dataDir, "backups"), 0755)
	dataFile = filepath.Join(dataDir, "mr-servicer-data.json")
	b, err := os.ReadFile(dataFile)
	if err == nil && len(b) > 0 {
		json.Unmarshal(b, &db)
	}
	if db.Shop == "" {
		db.Shop = "Mr. Servicer"
	}
	if db.Currency == "" {
		db.Currency = "AED"
	}
	if db.NextJob == 0 {
		db.NextJob = 1001
	}
	if db.Custom.Models == nil {
		db.Custom.Models = map[string][]string{}
	}
	if db.Custom.Colors == nil {
		db.Custom.Colors = map[string][]string{}
	}
	mu.Lock()
	saveLocked()
	mu.Unlock()
	backupDaily()
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
func readJSON(r *http.Request, v interface{}) { json.NewDecoder(r.Body).Decode(v) }
func limitBody(w http.ResponseWriter, r *http.Request) {
	// Photos are compressed in the browser; 24 MB is plenty for 6 photos.
	r.Body = http.MaxBytesReader(w, r.Body, 24<<20)
}
func currentUser(r *http.Request) *User {
	c, err := r.Cookie("mrs_session")
	if err != nil {
		return nil
	}
	uid, ok := sessions[c.Value]
	if !ok {
		return nil
	}
	for i := range db.Users {
		if db.Users[i].ID == uid && db.Users[i].Status == "approved" {
			return &db.Users[i]
		}
	}
	return nil
}
func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}
func setSession(w http.ResponseWriter, r *http.Request, uid string) {
	tok := randHex(24)
	sessions[tok] = uid
	http.SetCookie(w, &http.Cookie{Name: "mrs_session", Value: tok, Path: "/", HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: 60 * 60 * 24 * 30})
}
func publicUser(u User) map[string]interface{} {
	return map[string]interface{}{"id": u.ID, "name": u.Name, "phone": u.Phone, "login": u.Login, "role": u.Role, "status": u.Status, "created": u.Created}
}
func hasAdmin() bool {
	for _, u := range db.Users {
		if u.Role == "admin" {
			return true
		}
	}
	return false
}
func findLogin(login string) *User {
	login = strings.ToLower(strings.TrimSpace(login))
	for i := range db.Users {
		if strings.ToLower(db.Users[i].Login) == login {
			return &db.Users[i]
		}
	}
	return nil
}

func handleState(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	defer mu.Unlock()
	u := currentUser(r)
	out := map[string]interface{}{"needsSetup": !hasAdmin(), "shop": db.Shop, "currency": db.Currency, "custom": db.Custom}
	if u == nil {
		out["user"] = nil
		writeJSON(w, 200, out)
		return
	}
	out["user"] = publicUser(*u)
	if u.Role == "admin" {
		users := []map[string]interface{}{}
		for _, x := range db.Users {
			users = append(users, publicUser(x))
		}
		out["users"] = users
		out["jobs"] = db.Jobs
		out["parts"] = db.Parts
		out["purchases"] = db.Purchases
		out["expenses"] = db.Expenses
		out["incomes"] = db.Incomes
	} else {
		jobs := []Job{}
		for _, j := range db.Jobs {
			if j.TechID == u.ID {
				jobs = append(jobs, j)
			}
		}
		out["users"] = []map[string]interface{}{publicUser(*u)}
		out["jobs"] = jobs
		out["parts"] = db.Parts
		out["purchases"] = []Money{}
		out["expenses"] = []Money{}
		out["incomes"] = []Money{}
	}
	if out["jobs"] == nil {
		out["jobs"] = []Job{}
	}
	writeJSON(w, 200, out)
}

type AuthReq struct{ Name, Phone, Login, Password string }

func handleSetup(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	defer mu.Unlock()
	if hasAdmin() {
		writeJSON(w, 400, map[string]string{"error": "Admin already created. Please log in."})
		return
	}
	var q AuthReq
	readJSON(r, &q)
	if strings.TrimSpace(q.Name) == "" || strings.TrimSpace(q.Login) == "" || !validPassword(q.Password) {
		writeJSON(w, 400, map[string]string{"error": "Enter name and login ID. " + passwordRuleMsg})
		return
	}
	salt := randHex(8)
	u := User{ID: id("u"), Name: q.Name, Phone: q.Phone, Login: strings.TrimSpace(q.Login), Salt: salt, Hash: hashPass(salt, q.Password), Role: "admin", Status: "approved", Created: now()}
	db.Users = append(db.Users, u)
	saveLocked()
	setSession(w, r, u.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func handleSignup(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	defer mu.Unlock()
	var q AuthReq
	readJSON(r, &q)
	if strings.TrimSpace(q.Name) == "" || strings.TrimSpace(q.Login) == "" || !validPassword(q.Password) {
		writeJSON(w, 400, map[string]string{"error": "Enter name and login ID. " + passwordRuleMsg})
		return
	}
	if findLogin(q.Login) != nil {
		writeJSON(w, 400, map[string]string{"error": "This login ID is already used. Choose another."})
		return
	}
	salt := randHex(8)
	u := User{ID: id("u"), Name: q.Name, Phone: q.Phone, Login: strings.TrimSpace(q.Login), Salt: salt, Hash: hashPass(salt, q.Password), Role: "tech", Status: "pending", Created: now()}
	db.Users = append(db.Users, u)
	saveLocked()
	writeJSON(w, 200, map[string]string{"ok": "Account created. Wait for Admin approval."})
}
func handleLogin(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	defer mu.Unlock()
	var q AuthReq
	readJSON(r, &q)
	u := findLogin(q.Login)
	if u == nil || u.Hash != hashPass(u.Salt, q.Password) {
		writeJSON(w, 401, map[string]string{"error": "Wrong login ID or password."})
		return
	}
	if u.Status == "pending" {
		writeJSON(w, 403, map[string]string{"error": "Your account is waiting for Admin approval."})
		return
	}
	if u.Status != "approved" {
		writeJSON(w, 403, map[string]string{"error": "Your account is not active. Contact Admin."})
		return
	}
	setSession(w, r, u.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("mrs_session"); err == nil {
		delete(sessions, c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "mrs_session", Value: "", Path: "/", HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: -1})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

type Action struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

func findJob(jid string) *Job {
	for i := range db.Jobs {
		if db.Jobs[i].ID == jid {
			return &db.Jobs[i]
		}
	}
	return nil
}
func findUser(uid string) *User {
	for i := range db.Users {
		if db.Users[i].ID == uid {
			return &db.Users[i]
		}
	}
	return nil
}
func canJob(u *User, j *Job) bool { return u.Role == "admin" || j.TechID == u.ID }
func addNote(j *Job, by, kind, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	j.Notes = append(j.Notes, Note{At: now(), By: by, Kind: kind, Text: text})
}
func contains(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

func handleAction(w http.ResponseWriter, r *http.Request) {
	limitBody(w, r)
	mu.Lock()
	defer mu.Unlock()
	u := currentUser(r)
	if u == nil {
		writeJSON(w, 401, map[string]string{"error": "Please log in again."})
		return
	}
	var a Action
	readJSON(r, &a)
	adminOnly := map[string]bool{"addTechnician": true, "setUserStatus": true, "addPurchase": true, "addExpense": true, "addIncome": true, "saveSettings": true, "deleteCustom": true, "deleteMoney": true}
	if adminOnly[a.Type] && u.Role != "admin" {
		writeJSON(w, 403, map[string]string{"error": "Admin only."})
		return
	}
	errMsg := ""
	switch a.Type {
	case "addTechnician":
		var q AuthReq
		json.Unmarshal(a.Payload, &q)
		if q.Name == "" || q.Login == "" || !validPassword(q.Password) {
			errMsg = "Enter technician name and login ID. " + passwordRuleMsg
		} else if findLogin(q.Login) != nil {
			errMsg = "Login ID already used."
		} else {
			salt := randHex(8)
			db.Users = append(db.Users, User{ID: id("u"), Name: q.Name, Phone: q.Phone, Login: strings.TrimSpace(q.Login), Salt: salt, Hash: hashPass(salt, q.Password), Role: "tech", Status: "approved", Created: now()})
		}
	case "setUserStatus":
		var q struct{ ID, Status string }
		json.Unmarshal(a.Payload, &q)
		if x := findUser(q.ID); x != nil && x.Role != "admin" {
			x.Status = q.Status
		} else {
			errMsg = "Technician not found."
		}
	case "createJob":
		var j Job
		json.Unmarshal(a.Payload, &j)
		if u.Role != "admin" {
			j.TechID = u.ID
		}
		if j.DeviceType == "" {
			j.DeviceType = "Mobile"
		}
		if !contains([]string{"Mobile", "Printer", "Laptop", "Other Electronics"}, j.DeviceType) {
			j.DeviceType = "Other Electronics"
		}
		j.NoSpareParts = false // No Spare Parts is decided only at job closing, not entry
		j.TechQC = nil
		j.TechQCBy = ""
		j.TechQCAt = ""
		if len(j.Photos) > 6 {
			j.Photos = j.Photos[:6]
		}
		for _, ph := range j.Photos {
			if !strings.HasPrefix(ph, "data:image/") || len(ph) > 1200000 {
				errMsg = "One photo is too big. Please take the photo again."
			}
		}
		if strings.TrimSpace(j.Customer) == "" || strings.TrimSpace(j.Mobile) == "" {
			errMsg = "Customer name and mobile number are required."
		} else if errMsg != "" {
		} else {
			j.ID = id("j")
			j.Number = db.NextJob
			db.NextJob++
			j.Created = now()
			if j.Status == "" {
				j.Status = "pending"
			}
			if j.QC == nil {
				j.QC = map[string]string{}
			}
			j.Notes = []Note{{At: now(), By: u.Name, Kind: "Received", Text: "Device received. Complaint: " + j.Complaint}}
			j.Parts = []JobPart{}
			db.Jobs = append([]Job{j}, db.Jobs...)
		}
	case "updateJob":
		var q struct {
			ID, Status, Note, Kind string
			Estimate, Final, Paid  float64
			Warranty               string
			TechID                 *string
			NoSpareParts           *bool
			QC                     map[string]string
			TechQC                 map[string]string
			DeviceType             string
			Customer, Mobile, IMEI string
			Brand, Model, Color    string
			Complaint              string
		}
		json.Unmarshal(a.Payload, &q)
		j := findJob(q.ID)
		if j == nil || !canJob(u, j) {
			errMsg = "Job not found."
		} else {
			if q.Status != "" {
				j.Status = q.Status
				if q.Status == "delivered" || q.Status == "returned" {
					j.DeliveredAt = today()
				}
			}
			if q.Estimate > 0 {
				j.Estimate = q.Estimate
			}
			if q.Final > 0 {
				j.Final = q.Final
			}
			if q.Paid > 0 {
				j.Paid = q.Paid
			}
			if q.Warranty != "" {
				j.Warranty = q.Warranty
			}
			if q.TechID != nil && u.Role == "admin" {
				j.TechID = *q.TechID
			}
			// No Spare Parts only at closing (ready / delivered / returned), never at entry or general edit
			if q.NoSpareParts != nil && (q.Status == "ready" || q.Status == "delivered" || q.Status == "returned") {
				j.NoSpareParts = *q.NoSpareParts
				if j.NoSpareParts {
					addNote(j, u.Name, "Spare parts", "No spare parts needed for this service. Parts cost AED 0.")
				}
			}
			if q.DeviceType != "" && contains([]string{"Mobile", "Printer", "Laptop", "Other Electronics"}, q.DeviceType) {
				j.DeviceType = q.DeviceType
			}
			if len(q.TechQC) > 0 {
				j.TechQC = q.TechQC
				j.TechQCBy = u.Name
				j.TechQCAt = now()
				addNote(j, u.Name, "Technician quality check", "Quality check done by "+u.Name+".")
			}
			if len(q.QC) > 0 {
				if j.QC == nil {
					j.QC = map[string]string{}
				}
				for k, v := range q.QC {
					j.QC[k] = v
				}
			}
			if q.Customer != "" {
				j.Customer = q.Customer
			}
			if q.Mobile != "" {
				j.Mobile = q.Mobile
			}
			if q.Brand != "" {
				j.Brand = q.Brand
			}
			if q.Model != "" {
				j.Model = q.Model
			}
			if q.Color != "" {
				j.Color = q.Color
			}
			if q.Complaint != "" {
				j.Complaint = q.Complaint
			}
			// IMEI may be edited/cleared only when the edit form sends it with a marker note kind
			if q.Kind == "Edit job" {
				j.IMEI = q.IMEI
			}
			addNote(j, u.Name, q.Kind, q.Note)
		}
	case "assignJob":
		if u.Role != "admin" {
			errMsg = "Admin only."
			break
		}
		var q struct{ ID, TechID string }
		json.Unmarshal(a.Payload, &q)
		if j := findJob(q.ID); j != nil {
			j.TechID = q.TechID
			addNote(j, u.Name, "Assigned", "Job assigned by Admin.")
		} else {
			errMsg = "Job not found."
		}
	case "fitPart":
		var q struct {
			JobID, PartID, Name string
			Qty                 int
			Cost                float64
			SaveInventory       bool
		}
		json.Unmarshal(a.Payload, &q)
		j := findJob(q.JobID)
		if j == nil || !canJob(u, j) {
			errMsg = "Job not found."
			break
		}
		if q.Qty <= 0 {
			q.Qty = 1
		}
		name, cost := q.Name, q.Cost
		if q.PartID != "" {
			found := false
			for i := range db.Parts {
				if db.Parts[i].ID == q.PartID {
					if db.Parts[i].Stock < q.Qty {
						errMsg = "Not enough stock."
					} else {
						db.Parts[i].Stock -= q.Qty
						name = db.Parts[i].Name
						if cost == 0 {
							cost = db.Parts[i].Cost
						}
						found = true
					}
				}
			}
			if !found && errMsg == "" {
				errMsg = "Part not found in stock."
			}
		}
		if errMsg == "" {
			if strings.TrimSpace(name) == "" {
				errMsg = "Enter part name."
			} else {
				j.NoSpareParts = false
				j.Parts = append(j.Parts, JobPart{Name: name, Qty: q.Qty, Cost: cost})
				addNote(j, u.Name, "Spare part", fmt.Sprintf("Fitted %s x%d", name, q.Qty))
				if q.SaveInventory && q.PartID == "" {
					db.Parts = append(db.Parts, Part{ID: id("p"), Name: name, Stock: 0, Cost: cost})
				}
			}
		}
	case "addPart":
		var q Part
		json.Unmarshal(a.Payload, &q)
		if strings.TrimSpace(q.Name) == "" {
			errMsg = "Enter part name."
		} else {
			q.ID = id("p")
			db.Parts = append(db.Parts, q)
		}
	case "adminClose":
		if u.Role != "admin" {
			errMsg = "Admin only."
			break
		}
		var q struct {
			ID, Outcome, Diagnosis, WorkDone, Warranty, Note string
			Estimate, Final, Paid                            float64
			NoSpareParts                                     *bool
			TechID                                           *string
		}
		json.Unmarshal(a.Payload, &q)
		j := findJob(q.ID)
		if j == nil {
			errMsg = "Job not found."
			break
		}
		j.ClosedByAdmin = true
		if q.NoSpareParts != nil {
			j.NoSpareParts = *q.NoSpareParts
		}
		if q.TechID != nil {
			j.TechID = *q.TechID
		}
		if q.Estimate > 0 {
			j.Estimate = q.Estimate
		}
		if q.Final > 0 {
			j.Final = q.Final
		}
		if q.Paid > 0 {
			j.Paid = q.Paid
		}
		if q.Warranty != "" {
			j.Warranty = q.Warranty
		}
		addNote(j, u.Name, "Diagnosis (Admin)", q.Diagnosis)
		addNote(j, u.Name, "Work done (Admin)", q.WorkDone)
		switch q.Outcome {
		case "ready":
			j.Status = "ready"
		case "returned":
			j.Status = "returned"
			j.DeliveredAt = today()
		default:
			j.Status = "delivered"
			j.DeliveredAt = today()
		}
		addNote(j, u.Name, "Closed by Admin", "Closed by Admin in technician absence. Outcome: "+j.Status+". "+q.Note)
	case "addPurchase", "addExpense", "addIncome":
		var q Money
		json.Unmarshal(a.Payload, &q)
		if q.Amount <= 0 {
			errMsg = "Enter amount."
			break
		}
		if q.Date == "" {
			q.Date = today()
		}
		q.ID = id("m")
		if a.Type == "addPurchase" {
			db.Purchases = append([]Money{q}, db.Purchases...)
		}
		if a.Type == "addExpense" {
			db.Expenses = append([]Money{q}, db.Expenses...)
		}
		if a.Type == "addIncome" {
			db.Incomes = append([]Money{q}, db.Incomes...)
		}
	case "deleteMoney":
		var q struct{ List, ID string }
		json.Unmarshal(a.Payload, &q)
		del := func(list []Money) []Money {
			out := []Money{}
			for _, x := range list {
				if x.ID != q.ID {
					out = append(out, x)
				}
			}
			return out
		}
		if q.List == "purchases" {
			db.Purchases = del(db.Purchases)
		}
		if q.List == "expenses" {
			db.Expenses = del(db.Expenses)
		}
		if q.List == "incomes" {
			db.Incomes = del(db.Incomes)
		}
	case "saveSettings":
		var q struct{ Shop, Currency string }
		json.Unmarshal(a.Payload, &q)
		if q.Shop != "" {
			db.Shop = q.Shop
		}
		if q.Currency != "" {
			db.Currency = q.Currency
		}
	case "saveCustom":
		var q struct{ Kind, Brand, Model, Value string }
		json.Unmarshal(a.Payload, &q)
		v := strings.TrimSpace(q.Value)
		if v == "" {
			errMsg = "Nothing to save."
			break
		}
		if q.Kind == "brand" && !contains(db.Custom.Brands, v) {
			db.Custom.Brands = append(db.Custom.Brands, v)
		}
		if q.Kind == "model" {
			if db.Custom.Models[q.Brand] == nil {
				db.Custom.Models[q.Brand] = []string{}
			}
			if !contains(db.Custom.Models[q.Brand], v) {
				db.Custom.Models[q.Brand] = append(db.Custom.Models[q.Brand], v)
			}
		}
		if q.Kind == "color" {
			key := q.Brand + "|" + q.Model
			if db.Custom.Colors[key] == nil {
				db.Custom.Colors[key] = []string{}
			}
			if !contains(db.Custom.Colors[key], v) {
				db.Custom.Colors[key] = append(db.Custom.Colors[key], v)
			}
		}
	case "deleteCustom":
		var q struct{ Kind, Brand, Model, Value string }
		json.Unmarshal(a.Payload, &q)
		rm := func(list []string) []string {
			out := []string{}
			for _, x := range list {
				if !strings.EqualFold(x, q.Value) {
					out = append(out, x)
				}
			}
			return out
		}
		if q.Kind == "brand" {
			db.Custom.Brands = rm(db.Custom.Brands)
		}
		if q.Kind == "model" {
			db.Custom.Models[q.Brand] = rm(db.Custom.Models[q.Brand])
		}
		if q.Kind == "color" {
			k := q.Brand + "|" + q.Model
			db.Custom.Colors[k] = rm(db.Custom.Colors[k])
		}
	default:
		errMsg = "Unknown action."
	}
	if errMsg != "" {
		writeJSON(w, 400, map[string]string{"error": errMsg})
		return
	}
	saveLocked()
	backupDaily()
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func handleExport(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	defer mu.Unlock()
	u := currentUser(r)
	if u == nil {
		http.Error(w, "Login required", 401)
		return
	}
	kind := strings.TrimPrefix(r.URL.Path, "/api/export/")
	w.Header().Set("Content-Type", "text/csv")
	w.Header().Set("Content-Disposition", "attachment; filename=mr-servicer-"+kind+".csv")
	cw := csv.NewWriter(w)
	defer cw.Flush()
	techName := func(id string) string {
		if x := findUser(id); x != nil {
			return x.Name
		}
		return ""
	}
	if kind == "jobs" {
		cw.Write([]string{"Job No", "Date", "Customer", "Mobile", "Device Type", "IMEI / Serial", "Brand", "Model", "Colour", "Complaint", "Technician", "Status", "No Spare Parts", "Tech QC By", "Tech QC At", "Photos", "Final AED", "Paid AED", "Warranty", "Delivered"})
		for _, j := range db.Jobs {
			if u.Role != "admin" && j.TechID != u.ID {
				continue
			}
			dt := j.DeviceType
			if dt == "" {
				dt = "Mobile"
			}
			nsp := "No"
			if j.NoSpareParts {
				nsp = "Yes"
			}
			cw.Write([]string{strconv.Itoa(j.Number), j.Created, j.Customer, j.Mobile, dt, j.IMEI, j.Brand, j.Model, j.Color, j.Complaint, techName(j.TechID), j.Status, nsp, j.TechQCBy, j.TechQCAt, strconv.Itoa(len(j.Photos)), fmt.Sprintf("%.2f", j.Final), fmt.Sprintf("%.2f", j.Paid), j.Warranty, j.DeliveredAt})
		}
	} else if kind == "monthly" && u.Role == "admin" {
		cw.Write([]string{"Type", "Date", "Description", "Amount AED"})
		for _, j := range db.Jobs {
			if j.Status == "delivered" {
				cw.Write([]string{"Job income", j.DeliveredAt, fmt.Sprintf("Job %d %s %s", j.Number, j.Brand, j.Model), fmt.Sprintf("%.2f", j.Final)})
			}
		}
		for _, x := range db.Incomes {
			cw.Write([]string{"Other income", x.Date, x.Desc, fmt.Sprintf("%.2f", x.Amount)})
		}
		for _, x := range db.Purchases {
			cw.Write([]string{"Purchase", x.Date, x.Desc, fmt.Sprintf("%.2f", x.Amount)})
		}
		for _, x := range db.Expenses {
			cw.Write([]string{"Expense", x.Date, x.Desc, fmt.Sprintf("%.2f", x.Amount)})
		}
	} else if kind == "parts" {
		cw.Write([]string{"Part", "Stock", "Cost AED"})
		for _, p := range db.Parts {
			cw.Write([]string{p.Name, strconv.Itoa(p.Stock), fmt.Sprintf("%.2f", p.Cost)})
		}
	}
}
func handleBackup(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	defer mu.Unlock()
	u := currentUser(r)
	if u == nil || u.Role != "admin" {
		http.Error(w, "Admin only", 403)
		return
	}
	b, _ := os.ReadFile(dataFile)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename=mr-servicer-backup-"+today()+".json")
	w.Write(b)
}

func lanIPs() []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipnet, ok := a.(*net.IPNet); ok && !ipnet.IP.IsLoopback() && ipnet.IP.To4() != nil {
			out = append(out, ipnet.IP.String())
		}
	}
	return out
}
func openBrowser(url string) {
	if os.Getenv("MRSERVICER_NO_BROWSER") == "1" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	cmd.Start()
}
func main() {
	loadDB()
	port := os.Getenv("PORT") // website hosting (Render/Railway/Fly etc.)
	websiteMode := port != ""
	if port == "" {
		port = os.Getenv("MRSERVICER_PORT")
	}
	if port == "" {
		port = "8090"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"ok":true,"app":"Mr. Servicer"}`)
	})
	mux.HandleFunc("/api/state", handleState)
	mux.HandleFunc("/api/setup", handleSetup)
	mux.HandleFunc("/api/signup", handleSignup)
	mux.HandleFunc("/api/login", handleLogin)
	mux.HandleFunc("/api/logout", handleLogout)
	mux.HandleFunc("/api/action", handleAction)
	mux.HandleFunc("/api/export/", handleExport)
	mux.HandleFunc("/api/backup", handleBackup)
	mux.HandleFunc("/manifest.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		fmt.Fprint(w, `{"name":"Mr. Servicer","short_name":"Mr. Servicer","start_url":"/","display":"standalone","background_color":"#04090c","theme_color":"#04090c","icons":[{"src":"/icon-192.png","sizes":"192x192","type":"image/png","purpose":"any"},{"src":"/icon-512.png","sizes":"512x512","type":"image/png","purpose":"any maskable"}]}`)
	})
	mux.HandleFunc("/icon.svg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/svg+xml")
		fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><rect width="100" height="100" rx="22" fill="#0a0f13"/><g stroke="#00a99a" stroke-width="2.4" fill="none"><path d="M14 26 H32 L38 33"/><path d="M86 30 H68 L62 36"/><path d="M14 76 H32 L38 69"/><path d="M86 74 H68 L62 68"/><path d="M50 8 V20"/><path d="M50 92 V80"/></g><g fill="#0a0f13" stroke="#00e5cc" stroke-width="2.4"><circle cx="12" cy="26" r="4"/><circle cx="88" cy="30" r="4"/><circle cx="12" cy="76" r="4"/><circle cx="88" cy="74" r="4"/><circle cx="50" cy="9" r="4"/><circle cx="50" cy="91" r="4"/></g><text x="50" y="70" font-family="Arial,Helvetica,sans-serif" font-size="52" font-weight="900" fill="#00e5cc" text-anchor="middle">S</text></svg>`)
	})
	sub, _ := fs.Sub(assets, ".")
	mux.Handle("/", http.FileServer(http.FS(sub)))
	// SPA fallback handled by serving index at /
	fmt.Println("==================================================")
	fmt.Println("  MR. SERVICER - Premium Service Center Software")
	if websiteMode {
		fmt.Println("  Website mode (hosting)")
	} else {
		fmt.Println("  Windows 10 / Windows 11 (64-bit)")
	}
	fmt.Println("==================================================")
	fmt.Printf("  Admin PC:      http://localhost:%s\n", port)
	for _, ip := range lanIPs() {
		fmt.Printf("  Phone / Wi-Fi: http://%s:%s\n", ip, port)
	}
	fmt.Printf("  Data folder:   %s\n", dataDir)
	fmt.Println("  Keep this window OPEN while using Mr. Servicer.")
	fmt.Println("  Close this window to stop the software.")
	fmt.Println("==================================================")
	if !websiteMode {
		go func() { time.Sleep(700 * time.Millisecond); openBrowser("http://localhost:" + port) }()
	}
	err := http.ListenAndServe("0.0.0.0:"+port, mux)
	if err != nil {
		fmt.Println("ERROR: Could not start. Port", port, "may be busy.", err)
		if !websiteMode {
			fmt.Println("Press Enter to close...")
			fmt.Scanln()
		}
	}
}
