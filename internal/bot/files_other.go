//go:build !linux && !darwin

package bot

import "os"

// As with safefs.Open, do not fall back to path-based writes on unsupported hosts.
func directoryID(*os.File, bool) (string, error)                   { return "", os.ErrInvalid }
func databaseID(*os.File) (string, error)                          { return "", os.ErrInvalid }
func checkFile(*os.File) error                                     { return os.ErrInvalid }
func mkdirStage(*os.File, string, string) error                    { return os.ErrInvalid }
func installStage(*os.File, string, string) error                  { return os.ErrInvalid }
func lockHome(*os.File, bool) error                                { return os.ErrInvalid }
func openSkillFile(*os.File) (*os.File, string, error)             { return nil, "", os.ErrInvalid }
func removeSkill(*os.File, *os.File, string, string, string) error { return os.ErrInvalid }
