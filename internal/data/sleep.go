package data

import (
	"encoding/json"
	"time"
)

type Sleep struct {
	Id             string  `json:"sleep_id"`
	Duration       int64   `json:"sleep_duration,string"`
	Cached         *bool   `json:"cached,omitempty"`
	CacheSource    *string `json:"cache_source,omitempty"`
	CacheExpiresAt *int64  `json:"-"`
}

func (s *Sleep) MarshalBinary() ([]byte, error) {
	return json.Marshal(s)
}

func (s *Sleep) UnmarshalBinary(bytes []byte) error {
	return json.Unmarshal(bytes, s)
}

func (s *Sleep) GetId() string {
	if s == nil {
		return ""
	}
	return s.Id
}

func (s *Sleep) HasExpired() bool {
	if s == nil || s.CacheExpiresAt == nil {
		return true
	}
	return time.Since(time.Unix(0, *s.CacheExpiresAt)) >= 0
}

func (s *Sleep) Clone() *Sleep {
	if s == nil {
		return nil
	}
	clone := &Sleep{}
	clone.Id = s.Id
	clone.Duration = s.Duration
	clone.Cached = s.Cached
	clone.CacheSource = s.CacheSource
	clone.CacheExpiresAt = s.CacheExpiresAt
	return clone
}
