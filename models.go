package main

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
)

type Incident struct {
	ID              uuid.UUID   `json:"id"`
	Title           string      `json:"title"`
	Description     string      `json:"description"`
	Status          string      `json:"status"`
	Severity        string      `json:"severity"`
	AssignedTeam    *string     `json:"assigned_team"`
	VectorClock     VectorClock `json:"vector_clock"`
	VersionConflict bool        `json:"version_conflict"`
	UpdatedAt       time.Time   `json:"updated_at"`
}

// Support for JSONB in Postgres
func (vc VectorClock) Value() (driver.Value, error) {
	return json.Marshal(vc)
}

func (vc *VectorClock) Scan(value interface{}) error {
	b, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed")
	}
	return json.Unmarshal(b, &vc)
}
