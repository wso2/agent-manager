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

package portalclient

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
)

// The portal's content ZIP, laid out as Platform API sends it.
const (
	// contentFileName must end in .zip, or the portal refuses the upload.
	contentFileName = "content.zip"
	// contentRoot wraps everything in one folder: the portal reads a ZIP whose
	// only top-level entry is a folder as a wrapper.
	contentRoot = "content"
	// iconName is the thumbnail's base name; the portal shows "api-icon" as the icon.
	iconName = "api-icon"
	// landingPageName is the only name the portal takes for a Markdown landing
	// page, which it shows in place of its default overview.
	landingPageName = "api-content.md"
)

// iconExtensions maps a thumbnail's media type to its file extension.
var iconExtensions = map[string]string{"image/png": "png", "image/jpeg": "jpg"}

// ErrUnsupportedThumbnail means a thumbnail is not a PNG or JPEG image.
var ErrUnsupportedThumbnail = errors.New("the thumbnail must be a PNG or JPEG image")

// Thumbnail is a listing's icon.
type Thumbnail struct {
	MediaType string
	Content   []byte
}

// BuildContentArchive packs a listing's thumbnail and Markdown landing page
// (nil or empty for none) into the ZIP the portal reads:
// content/web/api-icon.<ext> and content/web/api-content.md. With neither it
// is an empty archive, which clears the listing's content.
func BuildContentArchive(thumbnail *Thumbnail, landingPage []byte) ([]byte, error) {
	type file struct {
		name    string
		content []byte
	}
	var files []file
	if thumbnail != nil {
		ext, ok := iconExtensions[thumbnail.MediaType]
		if !ok {
			return nil, ErrUnsupportedThumbnail
		}
		files = append(files, file{contentRoot + "/web/" + iconName + "." + ext, thumbnail.Content})
	}
	if len(bytes.TrimSpace(landingPage)) > 0 {
		files = append(files, file{contentRoot + "/web/" + landingPageName, landingPage})
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, err := zw.Create(f.name)
		if err != nil {
			return nil, fmt.Errorf("failed to add %q to the content archive: %w", f.name, err)
		}
		if _, err := w.Write(f.content); err != nil {
			return nil, fmt.Errorf("failed to write %q to the content archive: %w", f.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("failed to finish the content archive: %w", err)
	}
	return buf.Bytes(), nil
}
