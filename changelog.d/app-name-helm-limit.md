### Fixed
- **Breaking:** Each component name in a `CCLComponentSet` must be at most 25 characters.
  The name is the Helm release name, and charts start their object names with it, so a
  longer one could push a name such as a Service's past 63 characters, or the release
  name past Helm's 53, and the component never synced. A stored `CCLComponentSet` with a
  longer component name keeps working, but any change to its components is refused until
  that component is renamed; a rename tears down its Application and creates a new one.
