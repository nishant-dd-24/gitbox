package cli

import (
	"context"

	"github.com/nishant-dd-24/gitbox/internal/app"
)

// databases is what the interfaces show and do with the project's
// databases (D-086 u).
func (s *managedSession) databases() *app.DatabaseLink {
	return &app.DatabaseLink{
		List: func(ctx context.Context) ([]app.Database, error) {
			all, err := s.Project.Databases(ctx)
			var out []app.Database
			for _, d := range all {
				out = append(out, app.Database(d))
			}
			return out, err
		},
		Copy: func(ctx context.Context, name string) error { return app.InWords(s.CopyDatabase(ctx, name)) },
		Make: func(ctx context.Context, name string) error { return app.InWords(s.MakeDatabase(ctx, name)) },
	}
}

// databasesHere says at the end of a session which databases stay behind.
func (s *managedSession) databasesHere(ctx context.Context) (lines []string) {
	if !s.open {
		return nil
	}
	all, err := s.databases().List(ctx)
	if err != nil {
		return nil
	}
	for _, d := range all {
		if d.Here {
			lines = append(lines, d.Words())
		}
	}
	return lines
}
