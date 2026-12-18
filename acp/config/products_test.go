// Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
//
// Choreo Labs LLC licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package config

import (
	"slices"
	"strings"
	"testing"
)

func TestProductsFileParses(t *testing.T) {
	products := Products()
	if len(products) == 0 {
		t.Fatal("products.yaml lists no products")
	}
	seen := map[string]bool{}
	for _, p := range products {
		if !moduleNamePattern.MatchString(p.Name) {
			t.Errorf("product name %q is not lowercase letters, digits and dashes", p.Name)
		}
		if seen[p.Name] {
			t.Errorf("product %q is listed twice", p.Name)
		}
		seen[p.Name] = true
		if p.Title == "" || p.Dist == "" {
			t.Errorf("product %q needs a title and a dist name", p.Name)
		}
		if !moduleNamePattern.MatchString(p.Dist) {
			t.Errorf("product %q: dist %q is not lowercase letters, digits and dashes", p.Name, p.Dist)
		}
	}
}

func TestProductModulesAreKnown(t *testing.T) {
	for _, p := range Products() {
		for _, m := range slices.Concat(p.Modules, p.Optional) {
			if !slices.Contains(ProductModules, m) {
				t.Errorf("product %q names module %q, which is not one of %v", p.Name, m, ProductModules)
			}
		}
		for _, m := range p.Modules {
			if slices.Contains(p.Optional, m) {
				t.Errorf("product %q lists module %q as both on by default and optional", p.Name, m)
			}
		}
	}
}

func TestDefaultProduct(t *testing.T) {
	p, ok := LookupProduct(DefaultProduct)
	if !ok {
		t.Fatalf("the default product %q is not in products.yaml", DefaultProduct)
	}
	if DefaultProduct != "ai-gateway" {
		t.Errorf("DefaultProduct = %q, want ai-gateway", DefaultProduct)
	}
	if !slices.Equal(p.Modules, []string{"ai-gateway"}) {
		t.Errorf("ai-gateway modules = %v, want [ai-gateway]", p.Modules)
	}
	if _, ok := LookupProduct("no-such-product"); ok {
		t.Error("LookupProduct found a product that does not exist")
	}
}

func TestParseProductsRejectsBadYAML(t *testing.T) {
	_, err := parseProducts([]byte("products: [\n"))
	if err == nil || !strings.Contains(err.Error(), "parse products.yaml") {
		t.Fatalf("parseProducts(bad YAML) error = %v, want a parse products.yaml error", err)
	}
}

func TestParseProductsReadsRows(t *testing.T) {
	got, err := parseProducts([]byte("products:\n  - name: p\n    title: P\n    dist: p-dist\n    modules: [a]\n    optional: [b]\n"))
	if err != nil {
		t.Fatalf("parseProducts: %v", err)
	}
	want := []Product{{Name: "p", Title: "P", Dist: "p-dist", Modules: []string{"a"}, Optional: []string{"b"}}}
	if len(got) != 1 || got[0].Name != want[0].Name || got[0].Dist != want[0].Dist ||
		!slices.Equal(got[0].Modules, want[0].Modules) || !slices.Equal(got[0].Optional, want[0].Optional) {
		t.Errorf("parseProducts = %+v, want %+v", got, want)
	}
}

func TestMustLookupProduct(t *testing.T) {
	if got := MustLookupProduct(DefaultProduct); got.Name != DefaultProduct {
		t.Errorf("MustLookupProduct(%q).Name = %q", DefaultProduct, got.Name)
	}
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(r.(string), `unknown product "no-such-product"`) {
			t.Errorf("MustLookupProduct(unknown) panic = %v, want unknown product", r)
		}
	}()
	MustLookupProduct("no-such-product")
}
