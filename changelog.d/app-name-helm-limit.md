### Fixed
- **Breaking:** A `CCLComponentSet` name and each of its component names must be at most
  25 characters. Argo CD uses `<CCLComponentSet name>-<component name>` as the Helm
  release name, which Helm caps at 53, so a longer pair used to be accepted and then never
  sync. Delete a `CCLComponentSet` whose name is longer before upgrading: the API server
  then refuses every write to it, including the operator's removal of its finalizer. A
  stored `CCLComponentSet` with a longer component name keeps working, but any change to
  its components is refused until that component is renamed; a rename tears down its
  Application and creates a new one.
