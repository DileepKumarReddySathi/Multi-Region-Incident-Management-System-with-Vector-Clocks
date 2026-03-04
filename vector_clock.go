package main

import (
	"encoding/json"
)

type VectorClock map[string]int

func NewVectorClock() VectorClock {
	return make(VectorClock)
}

func (vc VectorClock) Increment(regionID string) {
	vc[regionID]++
}

type Order int

const (
	BEFORE Order = iota
	AFTER
	CONCURRENT
	EQUAL
)

func Compare(vc1, vc2 VectorClock) Order {
	vc1BeforeVc2 := true
	vc2BeforeVc1 := true

	// Check all keys in both clocks
	keys := make(map[string]bool)
	for k := range vc1 {
		keys[k] = true
	}
	for k := range vc2 {
		keys[k] = true
	}

	for k := range keys {
		v1 := vc1[k]
		v2 := vc2[k]
		if v1 < v2 {
			vc2BeforeVc1 = false
		} else if v1 > v2 {
			vc1BeforeVc2 = false
		}
	}

	if vc1BeforeVc2 && vc2BeforeVc1 {
		return EQUAL
	}
	if vc1BeforeVc2 {
		return BEFORE
	}
	if vc2BeforeVc1 {
		return AFTER
	}
	return CONCURRENT
}

func Merge(vc1, vc2 VectorClock) VectorClock {
	merged := NewVectorClock()
	for k, v := range vc1 {
		merged[k] = v
	}
	for k, v := range vc2 {
		if v > merged[k] {
			merged[k] = v
		}
	}
	return merged
}

func (vc VectorClock) String() string {
	b, _ := json.Marshal(vc)
	return string(b)
}

func (vc VectorClock) Clone() VectorClock {
	clone := NewVectorClock()
	for k, v := range vc {
		clone[k] = v
	}
	return clone
}
