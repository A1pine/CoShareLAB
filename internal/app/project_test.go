package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/cosharelab/cosharelab/internal/app"
	"github.com/cosharelab/cosharelab/internal/domain"
)

func TestUserProjectLifecycle(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)

	project, err := h.svc.CreateUserProject("lin", "Documentary", "post production", domain.VisibilityPublic)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if project.OwnerID != "lin" || project.Visibility != domain.VisibilityPublic {
		t.Fatalf("project = %+v", project)
	}
	wallet, ok := h.svc.Wallet(project.ID)
	if !ok || wallet.Available != 100 {
		t.Fatalf("wallet = %+v", wallet)
	}

	name, description, visibility := "Documentary 2027", "updated", domain.VisibilityPrivate
	updated, err := h.svc.UpdateUserProject(project.ID, "lin", app.ProjectPatch{
		Name: &name, Description: &description, Visibility: &visibility,
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.Name != name || updated.Description != description || updated.Visibility != visibility {
		t.Fatalf("updated = %+v", updated)
	}

	if _, err := h.svc.UpdateUserProject(project.ID, "mei", app.ProjectPatch{Name: &name}); !errors.Is(err, app.ErrForbidden) {
		t.Fatalf("non-owner update = %v", err)
	}
	if err := h.svc.DeleteUserProject(project.ID, "mei"); !errors.Is(err, app.ErrForbidden) {
		t.Fatalf("non-owner delete = %v", err)
	}

	view := submit(t, h, func(req *app.SubmitRequest) { req.ProjectID = project.ID })
	if err := h.svc.DeleteUserProject(project.ID, "lin"); !errors.Is(err, app.ErrProjectBusy) {
		t.Fatalf("busy delete = %v", err)
	}
	if _, err := h.svc.Act(context.Background(), view.ID, "cancel", "lin", app.ActionPayload{}); err != nil {
		t.Fatal(err)
	}
	if err := h.svc.DeleteUserProject(project.ID, "lin"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := h.repo.Project(project.ID); ok {
		t.Fatal("project still exists")
	}
	jobs := h.svc.Jobs(project.ID)
	if len(jobs) != 0 {
		t.Fatalf("jobs survived deletion: %+v", jobs)
	}
}

func TestUserProjectValidation(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	if _, err := h.svc.CreateUserProject("lin", "  ", "", domain.VisibilityPrivate); err == nil {
		t.Fatal("empty name must fail")
	}
	if _, err := h.svc.CreateUserProject("lin", "x", "", domain.Visibility("team")); err == nil {
		t.Fatal("invalid visibility must fail")
	}
	private, err := h.svc.CreateUserProject("lin", "Private", "", "")
	if err != nil || private.Visibility != domain.VisibilityPrivate {
		t.Fatalf("private default = %+v %v", private, err)
	}
}
