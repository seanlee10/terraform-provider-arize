package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

type recordedRequest struct {
	Method, Path string
	Body         map[string]interface{}
	RawBody      string
}

// restServer answers every request with status and body, and records the
// requests.
func restServer(t *testing.T, status int, body string) (*RESTClient, *[]recordedRequest) {
	var reqs []recordedRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec := recordedRequest{Method: r.Method, Path: r.URL.Path, RawBody: string(b)}
		_ = json.Unmarshal(b, &rec.Body)
		reqs = append(reqs, rec)
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(srv.Close)
	return NewREST(srv.URL, "k"), &reqs
}

const notFoundBody = `{"status":404,"title":"Not Found","detail":"Organization not found"}`

func TestCreateOrganization_OmitsUnsetDescription(t *testing.T) {
	c, reqs := restServer(t, 201, `{"id":"o1","name":"Eng","description":"","created_at":"t"}`)

	org, err := c.CreateOrganization(context.Background(), &CreateOrganizationInput{Name: "Eng"})
	if err != nil {
		t.Fatal(err)
	}
	if org.ID != "o1" {
		t.Fatalf("id = %q, want o1", org.ID)
	}
	r := (*reqs)[0]
	if r.Method != "POST" || r.Path != "/v2/organizations" || r.RawBody != `{"name":"Eng"}` {
		t.Fatalf("request = %+v, want POST /v2/organizations {\"name\":\"Eng\"}", r)
	}
}

func TestUpdateOrganization_NilDescriptionSendsNullToClearIt(t *testing.T) {
	c, reqs := restServer(t, 200, `{"id":"o1","name":"Eng","description":""}`)

	if _, err := c.UpdateOrganization(context.Background(), "o1", &UpdateOrganizationInput{Name: "Eng"}); err != nil {
		t.Fatal(err)
	}
	r := (*reqs)[0]
	want := map[string]interface{}{"name": "Eng", "description": nil}
	if r.Method != "PATCH" || r.Path != "/v2/organizations/o1" || !reflect.DeepEqual(r.Body, want) {
		t.Fatalf("request = %+v, want PATCH /v2/organizations/o1 %v", r, want)
	}
}

func TestGetOrganization_404IsNotFound(t *testing.T) {
	c, _ := restServer(t, 404, notFoundBody)

	if _, err := c.GetOrganization(context.Background(), "o1"); !errors.Is(err, ErrOrganizationNotFound) {
		t.Fatalf("err = %v, want ErrOrganizationNotFound", err)
	}
}

func TestDeleteOrganization_AlreadyGoneIsNotAnError(t *testing.T) {
	c, _ := restServer(t, 404, notFoundBody)

	if err := c.DeleteOrganization(context.Background(), "o1"); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

func TestAddOrganizationUser_SendsPredefinedRole(t *testing.T) {
	for role, want := range map[string]string{"admin": "ADMIN", "member": "MEMBER", "readOnly": "READ_ONLY", "annotator": "ANNOTATOR"} {
		c, reqs := restServer(t, 200, `{}`)

		if err := c.AddOrganizationUser(context.Background(), "o1", "u1", role); err != nil {
			t.Fatal(err)
		}
		r := (*reqs)[0]
		body := map[string]interface{}{"user_id": "u1", "role": map[string]interface{}{"type": "PREDEFINED", "name": want}}
		if r.Method != "POST" || r.Path != "/v2/organizations/o1/users" || !reflect.DeepEqual(r.Body, body) {
			t.Fatalf("role %s: request = %+v, want POST /v2/organizations/o1/users %v", role, r, body)
		}
	}
}

func TestAddOrganizationUser_UnknownRoleIsRejectedLocally(t *testing.T) {
	c, reqs := restServer(t, 200, `{}`)

	err := c.AddOrganizationUser(context.Background(), "o1", "u1", "owner")
	if err == nil || !strings.Contains(err.Error(), "owner") || len(*reqs) != 0 {
		t.Fatalf("err = %v, requests = %d; want an error naming the role and no request", err, len(*reqs))
	}
}

func TestRemoveOrganizationUser_AlreadyRemovedIsNotAnError(t *testing.T) {
	c, reqs := restServer(t, 404, `{"status":404,"title":"Not Found","detail":"User is not a member of this organization"}`)

	if err := c.RemoveOrganizationUser(context.Background(), "o1", "u1"); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if r := (*reqs)[0]; r.Method != "DELETE" || r.Path != "/v2/organizations/o1/users/u1" {
		t.Fatalf("request = %+v, want DELETE /v2/organizations/o1/users/u1", r)
	}
}

func TestRemoveOrganizationUser_OtherErrorsFail(t *testing.T) {
	c, _ := restServer(t, 403, `{"status":403,"title":"Forbidden","detail":"Requires organization admin"}`)

	if err := c.RemoveOrganizationUser(context.Background(), "o1", "u1"); err == nil {
		t.Fatal("err = nil, want the 403")
	}
}

func orgUsersPage(hasNext bool, cursor string, users ...string) string {
	return strings.Replace(spaceUsersPage(hasNext, cursor, users...), `"spaceUsers"`, `"accountOrganizationUsers"`, 1)
}

func TestGetOrganizationUser_FindsUserOnLaterPage(t *testing.T) {
	c, vars := gqlServer(t,
		orgUsersPage(true, "c1", `{"role":null,"membership":"ACCOUNT_ADMIN","user":{"id":"admin","email":"a@x.com"}}`),
		orgUsersPage(false, "", `{"role":"readOnly","membership":"EXPLICIT_MEMBERSHIP","user":{"id":"u1","email":"u1@x.com","name":"U One"}}`),
	)

	ou, err := c.GetOrganizationUser(context.Background(), "o1", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if !ou.IsExplicit() || ou.Role == nil || *ou.Role != "readOnly" || ou.User.Email != "u1@x.com" {
		t.Fatalf("user = %+v, want explicit readOnly u1@x.com", ou)
	}
	if after := (*vars)[1]["after"]; after != "c1" {
		t.Fatalf("second page after = %v, want c1", after)
	}
}

func TestGetOrganizationUser_MissingUserReturnsSentinel(t *testing.T) {
	c, _ := gqlServer(t, orgUsersPage(false, "", `{"role":"member","membership":"EXPLICIT_MEMBERSHIP","user":{"id":"other"}}`))

	if _, err := c.GetOrganizationUser(context.Background(), "o1", "u1"); !errors.Is(err, ErrOrganizationMemberNotFound) {
		t.Fatalf("err = %v, want ErrOrganizationMemberNotFound", err)
	}
}
