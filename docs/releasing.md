# Distribution

This server can be installed from GitHub without publishing to the npm registry. The versioned GitHub release also includes a compiled npm-format tarball, so users can install that without Git or a compiler.

For maintainers:

1. Update the version in package.json and the CLI version output together.
2. Run `npm ci`, `npm run check`, `npm test`, and `npm run test:package`.
3. Inspect `artifacts/anilist-manager-mcp-VERSION.tgz`. The package allowlist includes only compiled dist/, docs/, README.md, LICENSE and npm's required package metadata. Credentials, .env, tests and local configuration must be absent.
4. Commit and tag the tested revision. Verify CI on Windows, Linux and macOS.
5. Create the matching GitHub release and attach the tested tarball.

No npm registry publication has been performed. If you later choose to publish there, first confirm ownership/availability of the package name and configure npm authentication. The package already provides the anilist-mcp bin entry, license, repository metadata and build hooks. Do not advertise `npx anilist-manager-mcp` as available before publishing it.

The `prepare` build hook supports installs directly from the GitHub repository. The prebuilt tarball contains all runtime JavaScript and can be installed with lifecycle scripts disabled; the package smoke check verifies this in a fresh temporary directory.
