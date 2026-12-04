package domain

import "slices"

// Role is what an actor may do. Users are seeded demo accounts (statement Section 5);
// there is no production identity system.
type Role string

const (
	RoleSRE              Role = "sre"               // on-call: one screen, declares and drives incidents
	RolePlatformEngineer Role = "platform_engineer" // owns mesh config; the approver
	RoleServiceOwner     Role = "service_owner"     // accepts or rejects an attribution
	RoleEngManager       Role = "eng_manager"       // budget and reporting; read-mostly
	RoleAgent            Role = "agent"             // the bounded AI agent ("sardar")
	RoleSystem           Role = "system"            // pipeline stages, worker, scheduler
	RoleViewer           Role = "viewer"            // anonymous read-only access
)

// Actor is who performed a decision. It is recorded on every history event.
type Actor struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Role Role   `json:"role"`
}

// IsHuman reports whether a person, rather than the agent or the system, is acting.
func (a Actor) IsHuman() bool {
	switch a.Role {
	case RoleSRE, RolePlatformEngineer, RoleServiceOwner, RoleEngManager:
		return true
	default:
		return false
	}
}

// SystemActor identifies automated platform components in history.
func SystemActor(component string) Actor {
	return Actor{ID: component, Name: component, Role: RoleSystem}
}

// Permission is one guarded operation.
type Permission string

const (
	PermIncidentDeclare    Permission = "incident.declare"
	PermIncidentTransition Permission = "incident.transition"
	PermSeverityChange     Permission = "incident.severity"
	PermAttributionReview  Permission = "attribution.review"
	PermPlanPropose        Permission = "plan.propose"
	PermApprove            Permission = "action.approve"
	PermExecute            Permission = "action.execute"
	PermVerify             Permission = "incident.verify"
	PermClose              Permission = "incident.close"
	PermReopen             Permission = "incident.reopen"
	PermTakeOver           Permission = "incident.takeover"
	PermConfigEdit         Permission = "config.edit"
	PermScenarioInject     Permission = "scenario.inject"
	PermKillSwitch         Permission = "agent.killswitch"
)

// permissionMatrix is the server-side authorization policy. The UI only hides
// buttons; this table decides.
var permissionMatrix = map[Permission][]Role{
	PermIncidentDeclare:    {RoleSRE, RolePlatformEngineer, RoleSystem, RoleAgent},
	PermIncidentTransition: {RoleSRE, RolePlatformEngineer, RoleSystem, RoleAgent},
	PermSeverityChange:     {RoleSRE, RolePlatformEngineer, RoleSystem, RoleAgent},
	PermAttributionReview:  {RoleSRE, RolePlatformEngineer, RoleServiceOwner},
	PermPlanPropose:        {RoleSRE, RolePlatformEngineer, RoleSystem, RoleAgent},
	PermApprove:            {RolePlatformEngineer},
	PermExecute:            {RoleSRE, RolePlatformEngineer, RoleSystem, RoleAgent},
	PermVerify:             {RoleSRE, RolePlatformEngineer, RoleSystem, RoleAgent},
	PermClose:              {RoleSRE, RolePlatformEngineer}, // closure is a human act
	PermReopen:             {RoleSRE, RolePlatformEngineer, RoleServiceOwner},
	PermTakeOver:           {RoleSRE, RolePlatformEngineer},
	PermConfigEdit:         {RoleSRE, RolePlatformEngineer},
	PermScenarioInject:     {RoleSRE, RolePlatformEngineer},
	PermKillSwitch:         {RoleSRE, RolePlatformEngineer},
}

// RolesFor returns the roles that hold a permission.
func RolesFor(p Permission) []Role { return slices.Clone(permissionMatrix[p]) }

// Can reports whether the actor's role holds the permission.
func (a Actor) Can(p Permission) bool { return slices.Contains(permissionMatrix[p], a.Role) }

// Authorize returns a FORBIDDEN error naming the permission and the roles that hold it.
func Authorize(a Actor, p Permission) error {
	if a.Can(p) {
		return nil
	}
	roles := RolesFor(p)
	names := make([]string, len(roles))
	for i, r := range roles {
		names[i] = string(r)
	}
	return &Error{
		Code:    CodeForbidden,
		Message: "role " + string(a.Role) + " may not perform " + string(p),
		Detail:  "ask someone with one of these roles: " + join(names),
		Context: map[string]any{"permission": string(p), "required_roles": names, "your_role": string(a.Role)},
	}
}

func join(items []string) string {
	out := ""
	for i, s := range items {
		if i > 0 {
			out += ", "
		}
		out += s
	}
	return out
}
