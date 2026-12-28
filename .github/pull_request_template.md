## Summary

<!-- Briefly describe what this pull request changes and why. -->

Fixes #(issue number, if applicable)

## Type of Change

- [ ] Bug fix (non-breaking change that fixes an issue)
- [ ] New feature (non-breaking change that adds functionality)
- [ ] UI / UX polish
- [ ] Documentation / community health update
- [ ] Database migration included (`internal/db/migrations/`)

## Screenshots (for UI changes)

<!-- Please include screenshots covering Desktop & Mobile (and Light/Dark mode if applicable). -->

## Verification Checklist

- [ ] Ran `templ generate` (if any `.templ` files changed)
- [ ] Ran `npm run css:build` (if any styles or templates changed)
- [ ] Ran `go test ./...` and all tests pass
- [ ] Tested in both Light and Dark mode (for UI changes)
- [ ] Tested on mobile and desktop viewports (for UI changes)
- [ ] Bumped `CACHE_NAME` in `internal/web/static/sw.js` (if static assets changed)
- [ ] Verified no secrets, `.env` files, or personal tokens are included
