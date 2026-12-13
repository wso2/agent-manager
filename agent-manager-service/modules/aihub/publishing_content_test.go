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

package aihub

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aihub/portalclient"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
)

// pngBytes starts with the PNG signature, which is all content sniffing reads.
var pngBytes = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 32)...)

func zipEntries(t *testing.T, archive []byte) map[string]string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	require.NoError(t, err)
	out := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		require.NoError(t, err)
		b, err := io.ReadAll(rc)
		require.NoError(t, err)
		_ = rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestSaveDraftDetails(t *testing.T) {
	f := newFixture(t)
	f.pubs.GetFunc = notFound
	var saved *Publication
	f.pubs.CreateDraftFunc = func(_ context.Context, p *Publication) error { saved = p; return nil }

	l, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{
		DisplayName: "DeepWiki", Version: "v1",
		AgentVisibility: "hidden",
		Tags:            []string{" docs ", "docs", "", "wiki"},
		Labels:          []string{"partners"},
		Owners:          Owners{BusinessOwner: "Ann", TechnicalOwnerEmail: "dev@example.com"},
	})
	require.NoError(t, err)
	assert.Equal(t, AgentVisibilityHidden, saved.AgentVisibility)
	assert.Equal(t, []string{"docs", "wiki"}, saved.Tags)
	assert.Equal(t, []string{"partners"}, saved.Labels)
	assert.Equal(t, "Ann", *saved.BusinessOwner)
	assert.Nil(t, saved.BusinessOwnerEmail)
	assert.Equal(t, "dev@example.com", *saved.TechnicalOwnerEmail)
	assert.False(t, l.HasThumbnail)

	// Visibility defaults to VISIBLE, as on Platform API.
	_, err = f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", DraftInput{DisplayName: "D", Version: "v1"})
	require.NoError(t, err)
	assert.Equal(t, AgentVisibilityVisible, saved.AgentVisibility)
	assert.Nil(t, saved.Tags)
}

func TestSaveDraftDetailsRefusals(t *testing.T) {
	f := newFixture(t)
	f.pubs.GetFunc = notFound
	many := make([]string, maxListingTags+1)
	for i := range many {
		many[i] = uuid.NewString()
	}
	for name, in := range map[string]DraftInput{
		"visibility":  {AgentVisibility: "PUBLIC"},
		"owner email": {Owners: Owners{BusinessOwnerEmail: "not an email"}},
		"named email": {Owners: Owners{TechnicalOwnerEmail: "Dev <dev@example.com>"}},
		"long tag":    {Tags: []string{string(make([]byte, maxListingTagChars+1))}},
		"many tags":   {Tags: many},
	} {
		t.Run(name, func(t *testing.T) {
			in.DisplayName, in.Version = "D", "v1"
			// CreateDraftFunc nil: nothing may be saved.
			_, err := f.service().SaveDraft(context.Background(), testPortalOU, "partners", "deepwiki", in)
			assert.ErrorIs(t, err, httpx.ErrInvalidInput)
		})
	}
}

func TestPublishSendsDetailsThenContent(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(twoTools)
	draft.AgentVisibility, draft.Tags, draft.Labels = AgentVisibilityHidden, []string{"docs"}, []string{"partners"}
	owner := "Ann"
	draft.BusinessOwner = &owner
	f.onlyDraft(draft)
	f.pubs.GetContentFunc = func(_ context.Context, _ string, id uuid.UUID, kind string) (*Content, error) {
		assert.Equal(t, draft.ID, id)
		if kind == ContentThumbnail {
			return &Content{MediaType: "image/png", Content: pngBytes}, nil
		}
		return &Content{MediaType: "text/markdown", Content: []byte("# DeepWiki")}, nil
	}
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	var order []string
	f.client.CreateFunc = func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, l portalclient.Listing) error {
		order = append(order, "listing")
		assert.Equal(t, StatusPublished, l.Status)
		assert.Equal(t, AgentVisibilityHidden, l.AgentVisibility)
		assert.Equal(t, []string{"docs"}, l.Tags)
		assert.Equal(t, []string{"partners"}, l.Labels)
		assert.Equal(t, "Ann", l.Owners.BusinessOwner)
		return nil
	}
	f.client.PutContentFunc = func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, handle string, archive []byte) error {
		order = append(order, "content")
		assert.Equal(t, "deepwiki", handle)
		assert.Equal(t, map[string]string{
			"content/web/api-icon.png":   string(pngBytes),
			"content/web/api-content.md": "# DeepWiki",
		}, zipEntries(t, archive))
		return nil
	}
	f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
		live := *draft
		live.IsDraft = false
		return &live, true, nil
	}
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.Equal(t, []string{"listing", "content"}, order)
}

func TestPublishWithoutContentClearsIt(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(twoTools)
	f.onlyDraft(draft)
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	var sent []byte
	f.client.PutContentFunc = func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, _ string, archive []byte) error {
		sent = archive
		return nil
	}
	f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
		return draft, true, nil
	}
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.Empty(t, zipEntries(t, sent))
}

func TestPublishContentRefusedIsReported(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	f.client.PutContentFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string, []byte) error {
		return &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: 400}
	}
	// PromoteFunc nil: a listing whose content the portal refused is not recorded as published.
	// DeleteFunc nil: it stays on the portal; the next publish updates it.
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, ErrPortalRejected)
}

func TestRepublishContentRefusedKeepsTheListing(t *testing.T) {
	f := newFixture(t)
	draft, live := f.draft(twoTools), f.draft(twoTools)
	live.IsDraft = false
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		if isDraft {
			return draft, nil
		}
		return live, nil
	}
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return true, nil
	}
	f.client.UpdateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	f.client.PutContentFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string, []byte) error {
		return &portalclient.Error{Failure: portalclient.FailureRejected, StatusCode: 400}
	}
	// DeleteFunc nil: a listing that was already live is never taken down.
	_, _, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	assert.ErrorIs(t, err, ErrPortalRejected)
}

func liveListing(f *fixture, status string) *Publication {
	live := f.draft(twoTools)
	live.IsDraft, live.Status, live.AgentVisibility = false, &status, AgentVisibilityVisible
	f.pubs.GetFunc = func(_ context.Context, _ string, _, _ uuid.UUID, isDraft bool) (*Publication, error) {
		if isDraft {
			return nil, gorm.ErrRecordNotFound
		}
		return live, nil
	}
	return live
}

func TestDeprecate(t *testing.T) {
	f := newFixture(t)
	live := liveListing(f, StatusPublished)
	f.client.UpdateFunc = func(_ context.Context, _ portalclient.Target, _ portalclient.ListingKind, l portalclient.Listing) error {
		assert.Equal(t, StatusDeprecated, l.Status)
		assert.Nil(t, l.Definition, "the portal keeps the definition it has")
		assert.Equal(t, "deepwiki", l.Handle)
		return nil
	}
	f.pubs.DeprecateFunc = func(_ context.Context, _ string, id uuid.UUID, _ string) (*Publication, error) {
		assert.Equal(t, live.ID, id)
		out := *live
		status := StatusDeprecated
		out.Status = &status
		return &out, nil
	}
	l, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.Equal(t, StatusDeprecated, *l.Publication.Status)
	assert.Len(t, f.client.UpdateCalls(), 1)
}

func TestDeprecateRefusals(t *testing.T) {
	t.Run("already deprecated", func(t *testing.T) {
		f := newFixture(t)
		liveListing(f, StatusDeprecated)
		// UpdateFunc nil: the portal is not called.
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", "deepwiki")
		assert.ErrorIs(t, err, ErrStateConflict)
	})
	t.Run("not published", func(t *testing.T) {
		f := newFixture(t)
		f.onlyDraft(f.draft(twoTools))
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", "deepwiki")
		assert.ErrorIs(t, err, ErrStateConflict)
	})
	t.Run("changed during the call", func(t *testing.T) {
		f := newFixture(t)
		liveListing(f, StatusPublished)
		f.client.UpdateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
			return nil
		}
		f.pubs.DeprecateFunc = func(context.Context, string, uuid.UUID, string) (*Publication, error) {
			return nil, gorm.ErrRecordNotFound
		}
		_, err := f.service().Deprecate(context.Background(), testPortalOU, "partners", "deepwiki")
		assert.ErrorIs(t, err, ErrStateConflict)
	})
}

func TestSaveDraftThumbnail(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(twoTools)
	f.onlyDraft(draft)
	var stored *Content
	f.pubs.PutDraftContentFunc = func(_ context.Context, _ string, id uuid.UUID, kind string, c *Content, _ string) error {
		assert.Equal(t, draft.ID, id)
		assert.Equal(t, ContentThumbnail, kind)
		stored = c
		return nil
	}
	// The bytes decide the type and the directory part of the name goes.
	require.NoError(t, f.service().SaveDraftThumbnail(context.Background(), testPortalOU, "partners", "deepwiki", "../x/icon.png", pngBytes))
	assert.Equal(t, "image/png", stored.MediaType)
	assert.Equal(t, "icon.png", *stored.FileName)

	stored = nil
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	err := f.service().SaveDraftThumbnail(context.Background(), testPortalOU, "partners", "deepwiki", "icon.png", svg)
	assert.ErrorIs(t, err, ErrContentInvalid)
	err = f.service().SaveDraftThumbnail(context.Background(), testPortalOU, "partners", "deepwiki", "big.png",
		append(pngBytes, make([]byte, MaxThumbnailBytes)...))
	assert.ErrorIs(t, err, ErrContentTooLarge)
	assert.Nil(t, stored)
}

func TestSaveDraftLandingPage(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	var stored *Content
	calls := 0
	f.pubs.PutDraftContentFunc = func(_ context.Context, _ string, _ uuid.UUID, kind string, c *Content, _ string) error {
		assert.Equal(t, ContentLandingPage, kind)
		stored, calls = c, calls+1
		return nil
	}
	md := "# Hello\n<script>alert(1)</script>See <https://example.com> and <b>bold</b>.\n"
	require.NoError(t, f.service().SaveDraftLandingPage(context.Background(), testPortalOU, "partners", "deepwiki", []byte(md)))
	assert.Equal(t, "# Hello\nSee <https://example.com> and bold.\n", string(stored.Content))
	assert.Equal(t, "text/markdown", stored.MediaType)

	// A blank page (or one that is only HTML) removes it.
	require.NoError(t, f.service().SaveDraftLandingPage(context.Background(), testPortalOU, "partners", "deepwiki", []byte(" <p></p> ")))
	assert.Nil(t, stored)
	assert.Equal(t, 2, calls)

	err := f.service().SaveDraftLandingPage(context.Background(), testPortalOU, "partners", "deepwiki", []byte{0xff, 0xfe})
	assert.ErrorIs(t, err, ErrContentInvalid)
}

func TestDraftContentNeedsADraft(t *testing.T) {
	f := newFixture(t)
	f.pubs.GetFunc = notFound
	err := f.service().SaveDraftThumbnail(context.Background(), testPortalOU, "partners", "deepwiki", "icon.png", pngBytes)
	assert.ErrorIs(t, err, ErrDraftNotFound)
	_, err = f.service().GetPublicationContent(context.Background(), testPortalOU, "partners", "deepwiki", ContentThumbnail)
	assert.ErrorIs(t, err, ErrNotPublished)
}

func TestGetDraftContent(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	_, err := f.service().GetDraftContent(context.Background(), testPortalOU, "partners", "deepwiki", ContentLandingPage)
	assert.ErrorIs(t, err, ErrContentNotFound)

	f.pubs.GetContentFunc = func(context.Context, string, uuid.UUID, string) (*Content, error) {
		return &Content{MediaType: "text/markdown", Content: []byte("# Hi")}, nil
	}
	c, err := f.service().GetDraftContent(context.Background(), testPortalOU, "partners", "deepwiki", ContentLandingPage)
	require.NoError(t, err)
	assert.Equal(t, "# Hi", string(c.Content))
}

func TestListingViewReportsContent(t *testing.T) {
	f := newFixture(t)
	f.onlyDraft(f.draft(twoTools))
	f.pubs.ContentKindsFunc = func(context.Context, string, uuid.UUID) ([]string, error) {
		return []string{ContentLandingPage, ContentThumbnail}, nil
	}
	l, err := f.service().GetDraft(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.True(t, l.HasThumbnail)
	assert.True(t, l.HasLandingPage)
}

func TestStripEmbeddedHTMLDropsRawTextElements(t *testing.T) {
	for in, want := range map[string]string{
		"a<textarea><script>alert(1)</script></textarea>b": "ab",
		"a<title><img src=x onerror=alert(1)></title>b":    "ab",
		"a<noscript><script>x</script></noscript>b":        "ab",
		"a<iframe><script>x</script></iframe>b":            "ab",
		"a<xmp><b>x</b></xmp>b":                            "axb",
		"a<plaintext><script>x</script>":                   "a",
		"# Title\n<b>bold</b> <https://example.com>":       "# Title\nbold <https://example.com>",
		// An unclosed raw-text tag (a tool description mentioning one) keeps the rest of the page.
		"Sets the page `<title>` element.\n\n## Tools\n- **x**": "Sets the page `` element.\n\n## Tools\n- **x**",
		"a<plaintext>b\n<i>c</i>":                               "ab\nc",
		"a<title><title><title><script>x</script>t":             "at",
	} {
		assert.Equal(t, want, stripEmbeddedHTML(in), in)
	}
}

func TestPublishSucceedsWhenTheReplyCannotReadContentFlags(t *testing.T) {
	f := newFixture(t)
	draft := f.draft(twoTools)
	f.onlyDraft(draft)
	f.client.ExistsFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, string) (bool, error) {
		return false, nil
	}
	f.client.CreateFunc = func(context.Context, portalclient.Target, portalclient.ListingKind, portalclient.Listing) error {
		return nil
	}
	f.pubs.PromoteFunc = func(context.Context, string, uuid.UUID, time.Time, string) (*Publication, bool, error) {
		live := *draft
		live.IsDraft = false
		return &live, true, nil
	}
	f.pubs.ContentKindsFunc = func(context.Context, string, uuid.UUID) ([]string, error) {
		return nil, errors.New("db down")
	}
	l, created, err := f.service().Publish(context.Background(), testPortalOU, "partners", "deepwiki")
	require.NoError(t, err)
	assert.True(t, created)
	assert.Contains(t, l.ViewURL, "/mcp/deepwiki")
}
