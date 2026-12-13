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
	_ "embed"
	"fmt"
	"slices"
	"sync"

	"gopkg.in/yaml.v3"
)

// DefaultProduct is the product a binary is when nothing says otherwise.
const DefaultProduct = "ai-gateway"

// Product is a row of products.yaml: the core plus the modules on by default,
// the modules a user may switch on, and its distribution's name.
type Product struct {
	Name     string   `yaml:"name"`
	Title    string   `yaml:"title"`
	Dist     string   `yaml:"dist"`
	Modules  []string `yaml:"modules"`
	Optional []string `yaml:"optional"`
}

//go:embed products.yaml
var productsFile []byte

var loadProducts = sync.OnceValues(func() ([]Product, error) { return parseProducts(productsFile) })

// parseProducts reads a products file: a products list of Product rows.
func parseProducts(data []byte) ([]Product, error) {
	var f struct {
		Products []Product `yaml:"products"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse products.yaml: %w", err)
	}
	return f.Products, nil
}

// Products returns every product in products.yaml. The file is embedded, so a
// file that doesn't parse is a build defect and panics.
func Products() []Product {
	products, err := loadProducts()
	if err != nil {
		panic(err)
	}
	return slices.Clone(products)
}

// LookupProduct returns the product with the given name.
func LookupProduct(name string) (Product, bool) {
	for _, p := range Products() {
		if p.Name == name {
			return p, true
		}
	}
	return Product{}, false
}

// MustLookupProduct returns the product with the given name and panics when
// there is none. For a command's main, where the name is a constant.
func MustLookupProduct(name string) Product {
	p, ok := LookupProduct(name)
	if !ok {
		panic(fmt.Sprintf("unknown product %q", name))
	}
	return p
}
