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

// Command product-info prints a product of config/products.yaml as key=value
// lines for the release scripts: name, title, dist, and modules and optional
// as comma-separated lists.
package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/wso2/agent-manager/agent-manager-service/config"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: product-info <product>")
		os.Exit(2)
	}
	p, ok := config.LookupProduct(os.Args[1])
	if !ok {
		names := make([]string, 0, len(config.Products()))
		for _, known := range config.Products() {
			names = append(names, known.Name)
		}
		fmt.Fprintf(os.Stderr, "unknown product '%s' (known: %s)\n", os.Args[1], strings.Join(names, ", "))
		os.Exit(1)
	}
	fmt.Printf("name=%s\ntitle=%s\ndist=%s\nmodules=%s\noptional=%s\n",
		p.Name, p.Title, p.Dist, strings.Join(p.Modules, ","), strings.Join(p.Optional, ","))
}
