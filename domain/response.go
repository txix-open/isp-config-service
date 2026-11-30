package domain

import (
	"time"

	"github.com/txix-open/isp-kit/json"
)

type DeleteResponse struct {
	Deleted int
}

// AuditViolation names a config field that violates the secret policy in the
// module's active config: a UI-exposed field referencing a SECRET variable,
// or a sensitive field holding a plain value or a non-SECRET reference.
type AuditViolation struct {
	Module    string
	Path      string
	Variables []string
	Reason    string
}

type CreateUpdateConfigResponse struct {
	Config

	IsChanged bool
}

type ModuleInfo struct {
	Id                 string
	Name               string
	Active             bool
	LastConnectedAt    *time.Time
	LastDisconnectedAt *time.Time
	ConfigSchema       json.RawMessage `swaggertype:"object"`
	Status             []Connection
	CreatedAt          time.Time
}

type Connection struct {
	Id             string
	ModuleName     string
	LibVersion     string
	Version        string
	Address        Address
	IsModuleLeader bool
	Transport      string
	Endpoints      []EndpointDescriptor
	EstablishedAt  time.Time
}

type Address struct {
	Ip   string
	Port string
}

type EndpointDescriptor struct {
	HttpMethod string
	Path       string
	Inner      bool
}

type Config struct {
	Id        string
	Name      string
	ModuleId  string
	Valid     bool
	Data      json.RawMessage `swaggertype:"object"`
	Version   int
	Active    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

type ConfigVersion struct {
	Id            string
	ConfigId      string
	ConfigVersion int
	Data          json.RawMessage `swaggertype:"object"`
	CreatedAt     time.Time
}

type ConfigSchema struct {
	Id        string
	Version   string
	ModuleId  string
	Schema    json.RawMessage `swaggertype:"object"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

type ModuleRelation struct {
	Id              string
	Name            string
	RequiredModules []RequiredModuleType
}

type RequiredModuleType struct {
	Id   string
	Name string
}
