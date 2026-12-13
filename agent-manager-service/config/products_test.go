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
