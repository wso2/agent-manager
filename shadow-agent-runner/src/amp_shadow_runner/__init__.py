# Copyright (c) 2026, Choreo Labs LLC. (https://choreolabs.com).
#
# Choreo Labs licenses this file to you under the Apache License,
# Version 2.0 (the "License"); you may not use this file except
# in compliance with the License.
# You may obtain a copy of the License at
#
# http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.

"""Shadow agent runner for WSO2 Agent Manager.

The runner runs on the customer's machine, scans GitHub repositories for AI
agents with the bundled engine (``amp_shadow_runner.engine``) and saves
the confirmed agents in a results file, which the admin uploads in Agent Manager.
"""

from amp_shadow_runner._version import __version__

__all__ = ["__version__"]
