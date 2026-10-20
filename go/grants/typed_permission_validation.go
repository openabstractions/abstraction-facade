package grants

import (
	"context"
	wire "github.com/openabstractions/abstraction-asks/go/abstraction/asks/api"
	"github.com/openabstractions/abstraction-asks/go/typedpermission"
	identity "github.com/openabstractions/abstraction-identity"
	"github.com/openabstractions/abstraction-identity/fileid"
	"github.com/openabstractions/abstraction-identity/remote"
)

func readTypedPermissionDetails(ctx context.Context, reader typedpermission.PermissionDetailsReader, account, id string) (wire.TypedPermissionDetails, error) {
	return typedpermission.ReadPermissionDetailsContext(ctx, reader, account, id, typedpermission.Validators{PackagedProgramPrefix: identity.PackagedProgramPrefix,
		RemoteProgram: remote.ValidSubjectProgram,
		NativeProgram: fileid.ValidSubjectProgram,
		AskerProgram:  fileid.ValidOneBoxSubject,
		BoxTarget:     fileid.ValidBoxAppSubject,
	})
}

func typedPermissionValidators() typedpermission.Validators {
	return typedpermission.Validators{NativeProgram: fileid.ValidSubjectProgram, RemoteProgram: remote.ValidSubjectProgram, PackagedProgramPrefix: identity.PackagedProgramPrefix, AskerProgram: fileid.ValidOneBoxSubject, BoxTarget: fileid.ValidBoxAppSubject}
}

func readQuestionDetails(ctx context.Context, reader typedpermission.DetailsReader, account, id string) (wire.QuestionDetails, error) {
	return typedpermission.ReadDetailsContext(ctx, reader, account, id, typedPermissionValidators())
}
