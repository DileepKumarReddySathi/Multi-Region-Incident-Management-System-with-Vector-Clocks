package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

var (
	db       *sql.DB
	regionID string
	peers    []string
	port     string
	replicationPaused bool
	mu sync.Mutex
)

func main() {
	regionID = os.Getenv("REGION_ID")
	port = os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	dbURL := os.Getenv("DATABASE_URL")
	peerStr := os.Getenv("PEERS")
	if peerStr != "" {
		peers = strings.Split(peerStr, ",")
	}

	var err error
	db, err = sql.Open("postgres", dbURL)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	// Wait for DB to be ready
	for i := 0; i < 15; i++ {
		err = db.Ping()
		if err == nil {
			break
		}
		log.Printf("Waiting for database... %v", err)
		time.Sleep(1 * time.Second)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", handleRoot)
	mux.HandleFunc("/health", handleHealth)
	mux.HandleFunc("/incidents", handleIncidents)
	mux.HandleFunc("/incidents/", handleIncidentByID)
	mux.HandleFunc("/internal/replicate", handleReplicate)
	mux.HandleFunc("/debug/pause", handlePause)
	mux.HandleFunc("/debug/resume", handleResume)

	log.Printf("Starting region-%s on port %s", regionID, port)
	
	// Start replication worker
	go replicationWorker()

	log.Fatal(http.ListenAndServe(":"+port, mux))
}

func handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, "index.html")
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("OK"))
}

func handlePause(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	replicationPaused = true
	mu.Unlock()
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Replication Paused"))
}

func handleResume(w http.ResponseWriter, r *http.Request) {
	mu.Lock()
	replicationPaused = false
	mu.Unlock()
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Replication Resumed"))
}

func handleIncidents(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		createIncident(w, r)
	case http.MethodGet:
		listIncidents(w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func handleIncidentByID(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimPrefix(r.URL.Path, "/incidents/")
	if strings.HasSuffix(idStr, "/resolve") {
		idStr = strings.TrimSuffix(idStr, "/resolve")
		if r.Method == http.MethodPost {
			resolveIncident(idStr, w, r)
			return
		}
	}

	switch r.Method {
	case http.MethodPut:
		updateIncident(idStr, w, r)
	case http.MethodGet:
		getIncident(idStr, w, r)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func createIncident(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Severity    string `json:"severity"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	vc := NewVectorClock()
	// Initialize all known regions to 0
	vc["us"] = 0
	vc["eu"] = 0
	vc["apac"] = 0
	vc.Increment(regionID)

	incident := Incident{
		ID:              uuid.New(),
		Title:           req.Title,
		Description:     req.Description,
		Status:          "OPEN",
		Severity:        req.Severity,
		VectorClock:     vc,
		VersionConflict: false,
		UpdatedAt:       time.Now(),
	}

	_, err := db.Exec(`
		INSERT INTO incidents (id, title, description, status, severity, vector_clock, version_conflict, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		incident.ID, incident.Title, incident.Description, incident.Status, incident.Severity, incident.VectorClock, incident.VersionConflict, incident.UpdatedAt)

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(incident)
}

func updateIncident(idStr string, w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(idStr)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	var req struct {
		Status       string      `json:"status"`
		Severity     string      `json:"severity"`
		AssignedTeam *string     `json:"assigned_team"`
		VectorClock  VectorClock `json:"vector_clock"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Fetch existing
	var existing Incident
	err = db.QueryRow("SELECT id, vector_clock FROM incidents WHERE id = $1", id).Scan(&existing.ID, &existing.VectorClock)
	if err != nil {
		http.Error(w, "incident not found", http.StatusNotFound)
		return
	}

	// Compare clocks
	order := Compare(req.VectorClock, existing.VectorClock)
	if order == BEFORE {
		http.Error(w, "stale update", http.StatusConflict)
		return
	}

	// Increment local clock
	newVC := Merge(req.VectorClock, existing.VectorClock)
	newVC.Increment(regionID)

	_, err = db.Exec(`
		UPDATE incidents SET status = COALESCE(NULLIF($1, ''), status), 
		severity = COALESCE(NULLIF($2, ''), severity), 
		assigned_team = $3, 
		vector_clock = $4, 
		updated_at = NOW() 
		WHERE id = $5`,
		req.Status, req.Severity, req.AssignedTeam, newVC, id)

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Return updated
	getIncident(idStr, w, r)
}

func handleReplicate(w http.ResponseWriter, r *http.Request) {
	var incoming Incident
	if err := json.NewDecoder(r.Body).Decode(&incoming); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Fetch local
	var local Incident
	err := db.QueryRow("SELECT id, vector_clock, version_conflict FROM incidents WHERE id = $1", incoming.ID).Scan(&local.ID, &local.VectorClock, &local.VersionConflict)
	
	if err == sql.ErrNoRows {
		// New incident from another region
		_, err = db.Exec(`
			INSERT INTO incidents (id, title, description, status, severity, assigned_team, vector_clock, version_conflict, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			incoming.ID, incoming.Title, incoming.Description, incoming.Status, incoming.Severity, incoming.AssignedTeam, incoming.VectorClock, false, incoming.UpdatedAt)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	} else if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	order := Compare(incoming.VectorClock, local.VectorClock)
	switch order {
	case AFTER:
		// Overwrite
		_, err = db.Exec(`
			UPDATE incidents SET title = $1, description = $2, status = $3, severity = $4, assigned_team = $5, 
			vector_clock = $6, version_conflict = false, updated_at = $7 
			WHERE id = $8`,
			incoming.Title, incoming.Description, incoming.Status, incoming.Severity, incoming.AssignedTeam, 
			incoming.VectorClock, incoming.UpdatedAt, incoming.ID)
	case BEFORE, EQUAL:
		// Ignore
	case CONCURRENT:
		// Conflict
		mergedVC := Merge(incoming.VectorClock, local.VectorClock)
		_, err = db.Exec(`
			UPDATE incidents SET version_conflict = true, vector_clock = $1 WHERE id = $2`,
			mergedVC, incoming.ID)
	}

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func resolveIncident(idStr string, w http.ResponseWriter, r *http.Request) {
	id, _ := uuid.Parse(idStr)
	var req struct {
		Status       string  `json:"status"`
		AssignedTeam *string `json:"assigned_team"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	var vc VectorClock
	err := db.QueryRow("SELECT vector_clock FROM incidents WHERE id = $1 AND version_conflict = true", id).Scan(&vc)
	if err != nil {
		http.Error(w, "incident not found or not in conflict", http.StatusNotFound)
		return
	}

	vc.Increment(regionID)
	_, err = db.Exec(`
		UPDATE incidents SET status = $1, assigned_team = $2, version_conflict = false, vector_clock = $3, updated_at = NOW() 
		WHERE id = $4`,
		req.Status, req.AssignedTeam, vc, id)

	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	getIncident(idStr, w, r)
}

func listIncidents(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query("SELECT id, title, description, status, severity, assigned_team, vector_clock, version_conflict, updated_at FROM incidents")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	var incidents []Incident
	for rows.Next() {
		var inc Incident
		rows.Scan(&inc.ID, &inc.Title, &inc.Description, &inc.Status, &inc.Severity, &inc.AssignedTeam, &inc.VectorClock, &inc.VersionConflict, &inc.UpdatedAt)
		incidents = append(incidents, inc)
	}
	json.NewEncoder(w).Encode(incidents)
}

func getIncident(idStr string, w http.ResponseWriter, r *http.Request) {
	id, _ := uuid.Parse(idStr)
	var inc Incident
	err := db.QueryRow("SELECT id, title, description, status, severity, assigned_team, vector_clock, version_conflict, updated_at FROM incidents WHERE id = $1", id).Scan(
		&inc.ID, &inc.Title, &inc.Description, &inc.Status, &inc.Severity, &inc.AssignedTeam, &inc.VectorClock, &inc.VersionConflict, &inc.UpdatedAt)
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	json.NewEncoder(w).Encode(inc)
}

func replicationWorker() {
	for {
		time.Sleep(5 * time.Second)
		mu.Lock()
		if replicationPaused {
			mu.Unlock()
			continue
		}
		mu.Unlock()
		rows, err := db.Query("SELECT id, title, description, status, severity, assigned_team, vector_clock, version_conflict, updated_at FROM incidents")
		if err != nil {
			log.Printf("Replication error: %v", err)
			continue
		}

		var incidents []Incident
		for rows.Next() {
			var inc Incident
			rows.Scan(&inc.ID, &inc.Title, &inc.Description, &inc.Status, &inc.Severity, &inc.AssignedTeam, &inc.VectorClock, &inc.VersionConflict, &inc.UpdatedAt)
			incidents = append(incidents, inc)
		}
		rows.Close()

		for _, inc := range incidents {
			for _, peer := range peers {
				go replicateToPeer(peer, inc)
			}
		}
	}
}

func replicateToPeer(peer string, inc Incident) {
	// Skip if peer is empty
	if peer == "" {
		return
	}
	
	url := fmt.Sprintf("%s/internal/replicate", peer)
	data, _ := json.Marshal(inc)
	
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Post(url, "application/json", bytes.NewBuffer(data))
	if err != nil {
		// log.Printf("Failed to replicate to %s: %v", peer, err)
		return
	}
	defer resp.Body.Close()
}
