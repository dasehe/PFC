// SPDX-License-Identifier: AGPL-3.0-or-later
// Copyright (C) 2026 dasehe

package config

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/dasehe/pfc/internal/alerts"
	"github.com/dasehe/pfc/internal/calib"
)

// Mode defines how pfc-server controls PWM channels.
type Mode string

const (
	// ModeBIOS leaves every fan to the motherboard.
	ModeBIOS Mode = "bios"
	// ModeAuto lets PFC drive the fans from every sensor it has, host and guests.
	ModeAuto Mode = "auto"
)

// Sources of a curve besides "host" and "vm:<name>".
const (
	// SourceGuestGPUs is the hottest GPU of any virtual machine, including
	// machines added after the curve was made.
	SourceGuestGPUs = "gpus"
	SystemCurveID   = "auto-system"
)

// ParseMode also accepts the names used before 0.15.
func ParseMode(s Mode) (Mode, bool) {
	switch s {
	case ModeBIOS:
		return ModeBIOS, true
	case ModeAuto, "host", "vm-assisted", "manual":
		return ModeAuto, true
	}
	return "", false
}

const (
	CurrentSchemaVersion = 4
)

// Config holds the full persistent configuration for pfc-server.
type Config struct {
	SchemaVersion int          `json:"schema_version,omitempty"`
	Server        ServerConfig `json:"server"`
	Mode          Mode         `json:"mode"`
	CriticalTempC float64      `json:"critical_temp_c"`
	PollIntervalS int          `json:"poll_interval_s"`
	// FirstSetup asks for one complete detection and measurement on start; the
	// installer sets it and the wizard clears it.
	FirstSetup bool `json:"first_setup,omitempty"`
	// SetupDone is set once the All-in-one setup has been completed. Until
	// then nothing that drives the fans can be changed.
	SetupDone bool `json:"setup_done,omitempty"`
	// Knees is, per behaviour, the temperature where fans start speeding up on
	// this machine, taken from its resting temperature.
	Knees map[string]float64 `json:"knees,omitempty"`
	// Profiles are named Custom setups; ActiveProfile is the one in use.
	Profiles      []CoolingProfile `json:"cooling_profiles,omitempty"`
	ActiveProfile string           `json:"cooling_profile,omitempty"`
	// Helps is, per fan, the temperatures Thermal Impact Analysis saw it lower.
	Helps map[string][]string `json:"helps,omitempty"`
	// AirflowGoal is what the case airflow should favour: "" (leave it),
	// "dust", "balanced" or "cooling". IntakeLimit caps the intakes (0: 70).
	AirflowGoal string             `json:"airflow_goal,omitempty"`
	IntakeLimit int                `json:"intake_limit,omitempty"`
	Fans        []FanConfig        `json:"fans"`
	VMs         []VMConfig         `json:"vms,omitempty"`
	GPUControls []GPUControlConfig `json:"gpu_controls,omitempty"`
	Curves      []CurveConfig      `json:"curves"`
	UIPrefs     UIPrefs            `json:"ui_prefs,omitempty"`
	Alerts      alerts.Settings    `json:"alerts,omitempty"`
	// Preset is the behaviour in use: quiet, balanced, performance or custom.
	Preset string `json:"preset,omitempty"`
	// Custom remembers the hand made assignment while a preset is in use.
	Custom map[string]FanAssignment `json:"custom,omitempty"`
}

// VMConfig persists linked/configured VMs.
type VMConfig struct {
	Name    string `json:"name"`
	OS      string `json:"os"`
	Enabled bool   `json:"enabled"`
	// TokenHash authorizes telemetry for this VM only.
	TokenHash string `json:"token_hash,omitempty"`
}

// UIPrefs stores sensor aliases and which sensors the dashboard hides.
type UIPrefs struct {
	HiddenSensors []string          `json:"hidden_sensors,omitempty"`
	SensorAliases map[string]string `json:"sensor_aliases,omitempty"`
	// PinnedSensors are shown large on top; null means the default ones.
	PinnedSensors []string `json:"pinned_sensors"`
}

// FanAssignment is how one fan is regulated.
type FanAssignment struct {
	Mode      string `json:"mode,omitempty"`
	CurveID   string `json:"curve_id,omitempty"`
	ManualPWM int    `json:"manual_pwm,omitempty"`
}

// GPUControlConfig defines fan control for a host or VM-passthrough GPU.
type GPUControlConfig struct {
	ID       string `json:"id"`        // e.g. "vm:vDSH:gpu0"
	Name     string `json:"name"`      // friendly display name
	Mode     string `json:"mode"`      // "auto" (Zero-RPM/driver), "fixed", or "curve"
	FixedPWM int    `json:"fixed_pwm"` // 0..100
	CurveID  string `json:"curve_id"`
	MinPWM   int    `json:"min_pwm"`
	MaxPWM   int    `json:"max_pwm"`
}

const (
	DefaultAuthUser = "admin"
	DefaultAuthPass = "admin"
	RoleAdmin       = "admin"
	RoleUser        = "user"
)

// UserAccount stores a Web UI account and its role ("admin" or "user").
type UserAccount struct {
	Username     string `json:"username"`
	Role         string `json:"role"`
	PasswordHash string `json:"password_hash"`
}

type ServerConfig struct {
	ListenAddr       string        `json:"listen_addr"`
	AuthToken        string        `json:"auth_token"`
	NoAuth           bool          `json:"no_auth,omitempty"`
	GuestEnabled     bool          `json:"guest_enabled,omitempty"`
	AuthUser         string        `json:"auth_user,omitempty"`
	AuthPasswordHash string        `json:"auth_password_hash,omitempty"`
	Users            []UserAccount `json:"users,omitempty"`

	// SharedAgentTokenDisabled makes every VM use its own token.
	SharedAgentTokenDisabled bool       `json:"shared_agent_token_disabled,omitempty"`
	APITokens                []APIToken `json:"api_tokens,omitempty"`
	TLS                      TLSConfig  `json:"tls,omitempty"`
	// Integration: sites allowed to embed the UI or call the API from a browser.
	FrameAncestors []string `json:"frame_ancestors,omitempty"`
	CORSOrigins    []string `json:"cors_origins,omitempty"`
}

// TLSConfig serves HTTPS on a second port.
type TLSConfig struct {
	Enabled   bool   `json:"enabled,omitempty"`
	Addr      string `json:"addr,omitempty"` // default ":9877"
	CertFile  string `json:"cert_file,omitempty"`
	KeyFile   string `json:"key_file,omitempty"`
	HTTPSOnly bool   `json:"https_only,omitempty"`
}

// APIToken lets a program use the API. It is stored hashed.
type APIToken struct {
	Name    string `json:"name"`
	Role    string `json:"role"` // "admin", or "user" for read only
	Hash    string `json:"hash"`
	Created string `json:"created"`
}

// HashToken hashes a random token. Tokens have full entropy, so one SHA-256 is enough.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// EnsureUsers migrates legacy single-user fields into Users when empty.
func (s *ServerConfig) EnsureUsers() {
	if len(s.Users) > 0 {
		for i := range s.Users {
			if s.Users[i].Role != RoleAdmin && s.Users[i].Role != RoleUser {
				s.Users[i].Role = RoleUser
			}
		}
		return
	}
	u := s.AuthUser
	if u == "" {
		u = DefaultAuthUser
	}
	h := s.AuthPasswordHash
	if h == "" {
		h = HashPassword(DefaultAuthPass)
	}
	s.AuthUser = u
	s.AuthPasswordHash = h
	s.Users = []UserAccount{{Username: u, Role: RoleAdmin, PasswordHash: h}}
}

// FindUser returns the index of username in Users, or -1 if missing.
func (s ServerConfig) FindUser(username string) int {
	for i, u := range s.Users {
		if subtle.ConstantTimeCompare([]byte(u.Username), []byte(username)) == 1 {
			return i
		}
	}
	return -1
}

// AuthenticateUser verifies username and password and returns the matching account.
func (s ServerConfig) AuthenticateUser(username, plain string) (UserAccount, bool) {
	idx := s.FindUser(username)
	if idx < 0 {
		return UserAccount{}, false
	}
	u := s.Users[idx]
	if !verifyHash(u.PasswordHash, plain) {
		return UserAccount{}, false
	}
	return u, true
}

// AdminCount returns how many accounts currently hold the admin role.
func (s ServerConfig) AdminCount() int {
	n := 0
	for _, u := range s.Users {
		if u.Role == RoleAdmin {
			n++
		}
	}
	return n
}

// HashPassword hashes a plaintext password with a random salt using iterated SHA-256.
func HashPassword(plain string) string {
	saltBytes := make([]byte, 16)
	_, _ = rand.Read(saltBytes)
	salt := hex.EncodeToString(saltBytes)
	return salt + ":" + computeHash(salt, plain)
}

func computeHash(salt, plain string) string {
	sum := sha256.Sum256([]byte(salt + ":" + plain))
	for i := 0; i < 4096; i++ {
		sum = sha256.Sum256(sum[:])
	}
	return hex.EncodeToString(sum[:])
}

// SetPassword sets a newly salted password hash.
func (s *ServerConfig) SetPassword(plain string) {
	s.AuthPasswordHash = HashPassword(plain)
}

func verifyHash(stored, plain string) bool {
	if stored == "" {
		return false
	}
	parts := strings.SplitN(stored, ":", 2)
	if len(parts) != 2 {
		return false
	}
	got := computeHash(parts[0], plain)
	return subtle.ConstantTimeCompare([]byte(got), []byte(parts[1])) == 1
}

// VerifyPassword checks a plaintext password against the stored salted hash.
func (s ServerConfig) VerifyPassword(plain string) bool {
	return verifyHash(s.AuthPasswordHash, plain)
}

// IsDefaultCredentials returns true when admin / admin is still active.
func (s ServerConfig) IsDefaultCredentials() bool {
	if len(s.Users) > 0 {
		_, ok := s.AuthenticateUser(DefaultAuthUser, DefaultAuthPass)
		return ok
	}
	return s.AuthUser == DefaultAuthUser && s.VerifyPassword(DefaultAuthPass)
}

type FanConfig struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	DevicePath string `json:"device_path"`
	PWMChannel int    `json:"pwm_channel"`
	FanChannel int    `json:"fan_channel"`
	Mode       string `json:"mode,omitempty"` // "curve" (default) or "manual"
	MinPWM     int    `json:"min_pwm"`
	MaxPWM     int    `json:"max_pwm"`
	StartPWM   int    `json:"start_pwm,omitempty"`   // kickstart % from 0 RPM
	StopPWM    int    `json:"stop_pwm,omitempty"`    // minimum % to keep spinning
	EffMinPWM  int    `json:"eff_min_pwm,omitempty"` // raw PWM% corresponding to logical 0% / min RPM
	EffMaxPWM  int    `json:"eff_max_pwm,omitempty"` // raw PWM% corresponding to logical 100% / max RPM plateau
	MinRPM     int    `json:"min_rpm,omitempty"`     // measured minimum RPM
	MaxRPM     int    `json:"max_rpm,omitempty"`     // measured maximum RPM
	CurveID    string `json:"curve_id"`
	ManualPWM  int    `json:"manual_pwm"`
	Enabled    bool   `json:"enabled"`

	Kind string `json:"kind,omitempty"` // "fan" (default), "cpu" or "pump"
	// LearnedFloor is a minimum duty learned from stalls while driven.
	LearnedFloor int `json:"learned_floor,omitempty"`
	// Position is where in the case it sits (front, bottom, side, top, rear,
	// inside) and Slot which place there, as drawn.
	Position string `json:"position,omitempty"`
	Slot     int    `json:"slot,omitempty"`
	// Airflow is "intake", "exhaust" or empty; FanCount the fans on the header
	// and Radiator whether they blow through one.
	Airflow     string        `json:"airflow,omitempty"`
	FanCount    int           `json:"fan_count,omitempty"`
	Radiator    bool          `json:"radiator,omitempty"`
	RPMTable    []calib.Point `json:"rpm_table,omitempty"`   // measured duty -> speed
	Calibration string        `json:"calibration,omitempty"` // one line result of the last run
}

type SensorRef struct {
	Source   string `json:"source"`    // "host" or "vm:<vm_name>"
	SensorID string `json:"sensor_id"` // e.g. "k10temp:temp1" or "gpu_edge"
}

type CurvePoint struct {
	TempC float64 `json:"temp_c"`
	PWM   int     `json:"pwm"`
}

// CoolingProfile is a subprofile of Custom: the fans in groups, each group
// with its own curve or speed. A fan is in one group of a profile at most.
type CoolingProfile struct {
	ID     string     `json:"id"`
	Name   string     `json:"name"`
	Groups []FanGroup `json:"groups"`
	// Fans is how 0.24 and 0.25 stored a profile; Migrate turns it into groups.
	Fans map[string]FanAssignment `json:"fans,omitempty"`
}

// FanGroup is fans regulated together.
type FanGroup struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Fans      []string `json:"fans"`
	Mode      string   `json:"mode"` // "curve" or "manual"
	CurveID   string   `json:"curve_id,omitempty"`
	ManualPWM int      `json:"manual_pwm,omitempty"`
	// AutoSensors lets PFC choose what the curve reads from what the fans cool.
	AutoSensors bool `json:"auto_sensors,omitempty"`
}

type CurveConfig struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	CombineMode   string       `json:"combine_mode"` // "max" or "avg"
	Sources       []SensorRef  `json:"sources"`
	Points        []CurvePoint `json:"points"`
	HysteresisC   float64      `json:"hysteresis_c"`
	RampUpPctPerS float64      `json:"ramp_up_pct_per_s"`
	RampDnPctPerS float64      `json:"ramp_down_pct_per_s"`
	// ResponseS smooths the temperature over this many seconds, so short
	// spikes do not make the fans surge. The fail-safe always uses the raw value.
	ResponseS float64 `json:"response_s,omitempty"`
	// Profile names the behaviour a curve was made for by the setup; empty for
	// the curves of the Custom behaviour.
	Profile string `json:"profile,omitempty"`
}

// DefaultConfig returns a safe baseline configuration.
func DefaultConfig() *Config {
	return &Config{
		SchemaVersion: CurrentSchemaVersion,
		Server: func() ServerConfig {
			h := HashPassword(DefaultAuthPass)
			return ServerConfig{
				ListenAddr:       "0.0.0.0:9876",
				AuthToken:        GenerateToken(),
				AuthUser:         DefaultAuthUser,
				AuthPasswordHash: h,
				Users:            []UserAccount{{Username: DefaultAuthUser, Role: RoleAdmin, PasswordHash: h}},
			}
		}(),
		Mode:          ModeBIOS,
		CriticalTempC: 85.0,
		PollIntervalS: 1,
		Fans:          []FanConfig{},
		Curves: []CurveConfig{
			{
				ID:            "default-quiet",
				Name:          "Quiet Curve",
				CombineMode:   "max",
				Sources:       []SensorRef{},
				HysteresisC:   2.0,
				RampUpPctPerS: 15.0,
				RampDnPctPerS: 5.0,
				Points: []CurvePoint{
					{TempC: 35, PWM: 25},
					{TempC: 55, PWM: 40},
					{TempC: 70, PWM: 65},
					{TempC: 82, PWM: 100},
				},
			},
		},
	}
}

// Load reads config from disk, or creates a default config if missing.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := DefaultConfig()
			if saveErr := Save(path, cfg); saveErr != nil {
				return nil, saveErr
			}
			return cfg, nil
		}
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}
	if cfg.PollIntervalS <= 0 {
		cfg.PollIntervalS = 1
	}
	if cfg.CriticalTempC <= 0 {
		cfg.CriticalTempC = 85.0
	}
	if !cfg.Server.NoAuth && cfg.Server.AuthToken == "" {
		cfg.Server.AuthToken = GenerateToken()
	}
	if cfg.SchemaVersion <= 0 {
		cfg.SchemaVersion = CurrentSchemaVersion
	}
	cfg.Server.EnsureUsers()
	// A hand-edited file must not be able to disable the fail-safe.
	cfg.CriticalTempC = min(max(cfg.CriticalTempC, MinCriticalC), MaxCriticalC)
	Sanitize(&cfg)
	Migrate(&cfg)
	return &cfg, nil
}

// Save writes config atomically to disk.
func Save(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// GenerateToken creates a random hex token for VM agent authentication.
func GenerateToken() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "pfc-change-me-token"
	}
	return hex.EncodeToString(b)
}
