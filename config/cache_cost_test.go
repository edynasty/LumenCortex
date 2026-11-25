package config

import "testing"

func TestStage2CacheCostRatesAreDeepCloned(t *testing.T) {
	read, write := 0.1, 2.0
	source := Model{Cost: &Cost{Input: 1, Output: 3, CacheRead: &read, CacheWrite: &write}}

	cloned := cloneModel(source)
	*cloned.Cost.CacheRead = 7
	if *source.Cost.CacheRead != 0.1 {
		t.Fatal("cloneModel aliased cacheRead")
	}

	merged := mergeModel(Model{}, source)
	*merged.Cost.CacheWrite = 8
	if *source.Cost.CacheWrite != 2 {
		t.Fatal("mergeModel aliased cacheWrite")
	}

	cfg := &Config{providers: map[string]Provider{
		"test": {Models: map[string]Model{"cache": source}},
	}}
	resolved, err := cfg.Resolve("test/cache")
	if err != nil {
		t.Fatal(err)
	}
	*resolved.Cost.CacheRead = 9
	if *source.Cost.CacheRead != 0.1 {
		t.Fatal("Resolve aliased cacheRead")
	}
}
