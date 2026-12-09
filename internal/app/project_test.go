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

func TestProjectCollaborators(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 100)
	project, err := h.svc.CreateUserProject("lin", "Private", "", domain.VisibilityPrivate)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := h.svc.AddProjectMember(project.ID, "lin", "MEI", "Mei")
	if err != nil {
		t.Fatalf("add: %v", err)
	}
	if len(updated.Members) != 2 || updated.Members[1].UserID != "mei" || updated.Members[1].Name != "Mei" {
		t.Fatalf("members = %+v", updated.Members)
	}
	again, err := h.svc.AddProjectMember(project.ID, "lin", "mei", "Mei")
	if err != nil || len(again.Members) != 2 {
		t.Fatalf("duplicate add = %+v %v", again.Members, err)
	}
	if _, err := h.svc.AddProjectMember(project.ID, "mei", "ren", "Ren"); !errors.Is(err, app.ErrForbidden) {
		t.Fatalf("non-owner add = %v", err)
	}
	if _, err := h.svc.AddProjectMember(project.ID, "lin", "lin", "Lin"); err == nil {
		t.Fatal("owner cannot be added twice")
	}

	removed, err := h.svc.RemoveProjectMember(project.ID, "lin", "mei")
	if err != nil || len(removed.Members) != 1 {
		t.Fatalf("remove = %+v %v", removed, err)
	}
	if _, err := h.svc.RemoveProjectMember(project.ID, "lin", "lin"); err == nil {
		t.Fatal("owner cannot be removed")
	}

	public, err := h.svc.CreateUserProject("lin", "Public", "", domain.VisibilityPublic)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.AddProjectMember(public.ID, "lin", "mei", "Mei"); !errors.Is(err, app.ErrProjectNotPrivate) {
		t.Fatalf("public add = %v", err)
	}
}

func TestAdjustUserCredits(t *testing.T) {
	h := newHarness(t, defaultAccounts(), map[domain.GPUModel]int{domain.GPUL4: 1}, 0)
	if err := h.svc.EnsureWorkspace("proj_lin", "Lin Workspace", "lin", "Lin"); err != nil {
		t.Fatal(err)
	}
	wallet, err := h.svc.AdjustCredits("proj_lin", 50, "ledger.adjust.add")
	if err != nil || wallet.Available != 150 || wallet.Granted != 150 {
		t.Fatalf("add = %+v %v", wallet, err)
	}
	wallet, err = h.svc.AdjustCredits("proj_lin", -30, "ledger.adjust.remove")
	if err != nil || wallet.Available != 120 || wallet.Granted != 120 {
		t.Fatalf("remove = %+v %v", wallet, err)
	}
	_, err = h.svc.AdjustCredits("proj_lin", -1000, "ledger.adjust.remove")
	var validation *app.ValidationError
	if !errors.As(err, &validation) || validation.Code != "credit_insufficient" {
		t.Fatalf("overdraw = %v", err)
	}
	total := 0.0
	for _, item := range h.svc.Wallets() {
		total += item.Available
	}
	if total < 120 {
		t.Fatalf("wallets = %+v", h.svc.Wallets())
	}
}
