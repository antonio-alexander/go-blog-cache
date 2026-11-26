package data

import (
	"encoding/json"
	"fmt"
)

type Employee struct {
	EmpNo          int64   `json:"emp_no"`
	BirthDate      int64   `json:"birth_date"`
	FirstName      string  `json:"first_name"`
	LastName       string  `json:"last_name"`
	Gender         string  `json:"gender"`
	HireDate       int64   `json:"hire_date"`
	Cached         *bool   `json:"cached,omitempty"`
	CacheSource    *string `json:"cache_source,omitempty"`
	CacheExpiresAt *int64  `json:"-"`
}

func (e *Employee) MarshalBinary() ([]byte, error) {
	return json.Marshal(e)
}

func (e *Employee) UnmarshalBinary(bytes []byte) error {
	return json.Unmarshal(bytes, e)
}

func (e *Employee) GetId() string {
	if e == nil {
		return ""
	}
	return fmt.Sprint(e.EmpNo)
}

func (e *Employee) Clone() *Employee {
	if e == nil {
		return nil
	}
	clone := &Employee{}
	clone.EmpNo = e.EmpNo
	clone.BirthDate = e.BirthDate
	clone.FirstName = e.FirstName
	clone.LastName = e.LastName
	clone.Gender = e.Gender
	clone.HireDate = e.HireDate
	clone.Cached = e.Cached
	clone.CacheSource = e.CacheSource
	clone.CacheExpiresAt = e.CacheExpiresAt
	return clone
}
