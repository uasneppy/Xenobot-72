package models

import (
	"database/sql/driver"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
)

func jsonbBytes(value any) ([]byte, error) {
	switch v := value.(type) {
	case []byte:
		return v, nil
	case string:
		return []byte(v), nil
	default:
		return nil, errors.New("type assertion to []byte or string failed")
	}
}

type Button struct {
	Name     string `gorm:"column:name" json:"name,omitempty"`
	Url      string `gorm:"column:url" json:"url,omitempty"`
	SameLine bool   `gorm:"column:btn_sameline;default:false" json:"btn_sameline" default:"false"`
}

type ButtonArray []Button

func (ba *ButtonArray) Scan(value any) error {
	if value == nil {
		*ba = ButtonArray{}
		return nil
	}

	data, err := jsonbBytes(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, ba)
}

func (ba ButtonArray) Value() (driver.Value, error) {
	if len(ba) == 0 {
		return "[]", nil
	}
	return json.Marshal(ba)
}

type StringArray []string

func (sa *StringArray) Scan(value any) error {
	if value == nil {
		*sa = StringArray{}
		return nil
	}

	data, err := jsonbBytes(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, sa)
}

func (sa StringArray) Value() (driver.Value, error) {
	if len(sa) == 0 {
		return "[]", nil
	}
	return json.Marshal(sa)
}

type Int64Array []int64

func (ia *Int64Array) Scan(value any) error {
	if value == nil {
		*ia = Int64Array{}
		return nil
	}

	data, err := jsonbBytes(value)
	if err != nil {
		return err
	}

	return json.Unmarshal(data, ia)
}

func (ia Int64Array) Value() (driver.Value, error) {
	if len(ia) == 0 {
		return "[]", nil
	}
	return json.Marshal(ia)
}

// Vector is one embedding: float32 values packed little-endian (math.Float32bits) into a
// BYTEA column. The packing is repository-internal storage for the Go-cosine backend
// (Phase 50, P50-01 fallback); every test database (SQLite blob, PostgreSQL bytea) delivers
// the packed bytes back unchanged.
type Vector []float32

func (v *Vector) Scan(value any) error {
	if value == nil {
		*v = Vector{}
		return nil
	}
	data, err := jsonbBytes(value)
	if err != nil {
		return err
	}
	if len(data)%4 != 0 {
		return errors.New("vector: packed length is not a multiple of 4")
	}
	out := make(Vector, len(data)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[i*4:]))
	}
	*v = out
	return nil
}

func (v Vector) Value() (driver.Value, error) {
	if len(v) == 0 {
		return []byte{}, nil
	}
	data := make([]byte, len(v)*4)
	for i, f := range v {
		binary.LittleEndian.PutUint32(data[i*4:], math.Float32bits(f))
	}
	return data, nil
}
