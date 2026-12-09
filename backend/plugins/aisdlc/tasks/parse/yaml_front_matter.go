/*
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements.  See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License.  You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package parse

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// Only YAML front matter is interpreted. The prose remains available through
// the collected raw file and the revision-pinned GitLab evidence URI.
func parseYAMLFrontMatter(body string, dest any) error {
	body = strings.TrimPrefix(body, "\ufeff")
	lines := strings.Split(body, "\n")
	if len(lines) < 3 || strings.TrimSpace(lines[0]) != "---" {
		return fmt.Errorf("missing YAML front matter")
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "---" {
			return yaml.Unmarshal([]byte(strings.Join(lines[1:i], "\n")), dest)
		}
	}
	return fmt.Errorf("unterminated YAML front matter")
}
