// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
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

// Command ledger-verify checks every session hash chain in a ledger file.
package main

import (
	"fmt"
	"os"

	"github.com/wso2/agent-manager/samples/chrome-debug-agent/internal/ledger"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: ledger-verify <ledger.jsonl>")
		os.Exit(2)
	}
	if err := ledger.Verify(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "ledger verification FAILED:", err)
		os.Exit(1)
	}
	fmt.Println("ledger OK: every session chain is intact")
}
