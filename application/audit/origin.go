package audit

import (
	"context"

	auditdomain "github.com/lcmps/retroxide/domain/audit"
	"github.com/lcmps/retroxide/domain/identity"
)

// Origin is where a request came from. The HTTP layer attaches it to the request context, so
// recorded events carry it without services passing it along.
type Origin struct {
	IP        string
	RequestID string
}

// Actor is who performed an action.
type Actor struct {
	Kind auditdomain.ActorKind
	ID   string
	Name string
}

type originKey struct{}

type actorKey struct{}

// WithOrigin returns ctx carrying origin.
func WithOrigin(ctx context.Context, origin Origin) context.Context {
	return context.WithValue(ctx, originKey{}, origin)
}

// OriginFrom returns the origin ctx carries, if any.
func OriginFrom(ctx context.Context) Origin {
	origin, _ := ctx.Value(originKey{}).(Origin)
	return origin
}

// WithRequester returns ctx carrying the signed-in requester, who becomes the actor of events
// recorded without one.
func WithRequester(ctx context.Context, requester identity.Requester) context.Context {
	return context.WithValue(ctx, actorKey{}, ActorOf(requester))
}

// ActorFrom returns the actor ctx carries, if any.
func ActorFrom(ctx context.Context) (Actor, bool) {
	actor, ok := ctx.Value(actorKey{}).(Actor)
	return actor, ok
}

// ActorOf describes requester as an actor. A requester with no user is the system.
func ActorOf(requester identity.Requester) Actor {
	switch {
	case requester.UserID == "":
		return Actor{Kind: auditdomain.ActorSystem}
	case requester.Role == identity.RoleClient:
		return Actor{Kind: auditdomain.ActorClient, ID: requester.UserID}
	default:
		return Actor{Kind: auditdomain.ActorUser, ID: requester.UserID}
	}
}

// By returns event with its actor set to requester.
func By(requester identity.Requester, event auditdomain.Event) auditdomain.Event {
	actor := ActorOf(requester)
	event.ActorKind, event.ActorID = actor.Kind, actor.ID
	return event
}
