//go:build !unix

package githubauth

import "os"

func credentialPipeIdentity(*os.File) (string, error)           { return "", errCredentialUnavailable }
func verifiedCredentialPipe(*os.File, string) (*os.File, error) { return nil, errCredentialUnavailable }
