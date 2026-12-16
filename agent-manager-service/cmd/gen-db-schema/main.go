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

// Command gen-db-schema writes the schema file of each server database (dbschema.Drivers) for the full distribution
// (every first-party module), under the repository root it is given. `make schema` runs it after schemagen, so it
// embeds the module migrations schemagen just wrote.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/wso2/agent-manager/agent-manager-service/internal/dbschema"
	"github.com/wso2/agent-manager/agent-manager-service/internal/migrate"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	_ "github.com/wso2/agent-manager/agent-manager-service/modules/all" // the modules amp ships
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gen-db-schema REPO_ROOT")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "gen-db-schema:", err)
		os.Exit(1)
	}
}

func run(root string) error {
	for _, d := range dbschema.Drivers {
		cs, err := migrate.Components(d, modkit.Registered())
		if err != nil {
			return err
		}
		out, err := dbschema.Render(d, cs)
		if err != nil {
			return err
		}
		path := filepath.Join(root, dbschema.Path(d))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
			return err
		}
		fmt.Println("wrote", path)
	}
	return nil
}
