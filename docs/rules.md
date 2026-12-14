# Rule reference

Generated from the rule registry. Run `make rules-update` to refresh it.

This reference describes the current rule registry. Registry JSON and source explanations require v0.2.0 or newer.

- [announcements-conditions](#announcements-conditions)
- [announcements-entry](#announcements-entry)
- [announcements-file](#announcements-file)
- [announcements-role](#announcements-role)
- [ansible-source-header](#ansible-source-header)
- [ansible-static-import](#ansible-static-import)
- [ansible-tag-name](#ansible-tag-name)
- [ansible-when-list](#ansible-when-list)
- [ansible-when-parentheses](#ansible-when-parentheses)
- [cloudflare-auth-contract](#cloudflare-auth-contract)
- [computed-default-documentation](#computed-default-documentation)
- [defaults-sections](#defaults-sections)
- [docker-aggregate-contract](#docker-aggregate-contract)
- [docker-empty-layers](#docker-empty-layers)
- [docker-healthcheck-mode](#docker-healthcheck-mode)
- [docker-healthcheck-shape](#docker-healthcheck-shape)
- [docker-helper-arguments](#docker-helper-arguments)
- [docker-image-contract](#docker-image-contract)
- [docker-vars-policy](#docker-vars-policy)
- [git-clone-resource](#git-clone-resource)
- [include-loop-var](#include-loop-var)
- [jinja-conditional-length](#jinja-conditional-length)
- [jinja-layout](#jinja-layout)
- [jinja-redundant-conditional-parentheses](#jinja-redundant-conditional-parentheses)
- [lint-directive](#lint-directive)
- [lookup-conditional-argument](#lookup-conditional-argument)
- [network-health-contract](#network-health-contract)
- [paths-role-var](#paths-role-var)
- [role-directory-name](#role-directory-name)
- [role-docker-state](#role-docker-state)
- [role-instance-loop](#role-instance-loop)
- [role-lookup-target](#role-lookup-target)
- [role-metadata-owned-keys](#role-metadata-owned-keys)
- [role-metadata-required](#role-metadata-required)
- [role-metadata-schema](#role-metadata-schema)
- [role-mount-appdata](#role-mount-appdata)
- [role-paths-not-in-tasks](#role-paths-not-in-tasks)
- [role-renamed-reference](#role-renamed-reference)
- [role-var-empty-default](#role-var-empty-default)
- [role-variable-prefix](#role-variable-prefix)
- [role-web-contract](#role-web-contract)
- [section-spacing](#section-spacing)
- [svm-github-api-resource](#svm-github-api-resource)
- [template-partial-coverage](#template-partial-coverage)
- [template-syntax](#template-syntax)
- [traefik-adapter-contract](#traefik-adapter-contract)
- [traefik-api-contract](#traefik-api-contract)
- [traefik-renderer-contract](#traefik-renderer-contract)
- [variable-duplicate](#variable-duplicate)

## announcements-conditions

Write announcement conditions as contract version 1 defines them

An entry's conditions is a list of conditions, each a mapping with exactly one kind: folder, file, folder_match, file_match, role, variable, any, all or not, nested at most four deep and at most 32 per entry. A value is a nonempty string as YAML 1.1 reads it, so quote it. A path is absolute or starts with {appdata} or {role:<name>} as its whole first component, without empty, . or .. components, within 4,096 bytes and 255 per component; a role name is a lower-case letter, then lower-case letters, digits and _; a variable name (ANN-C060), which sb looks for among localhost.yml's top-level keys, is an ASCII letter or _, then ASCII letters, digits, _ and -, at most 255 bytes, and a name no role knows isn't reported. Each folder_match or file_match component is read as sb reads it, with sb's own regex code (Rust's regex 1.13 with Unicode off): a regex that doesn't compile (ANN-C030), compiles to more than 64 KiB (ANN-C031) or nests deeper than 200 (ANN-C032) is reported with regex's reason on one line. A pattern whose components are all plain says the same as folder or file, which check --fix writes instead, renaming only the key. Every problem is reported, the first of each value, with the entry and the condition's place (conditions[0].any[1].role) and the contract's code, ANN-C001 to ANN-C032, ANN-C040 or ANN-C060.

Source kinds: announcements. Scope: file. Automatic fix: true.

Expected example:

```yaml
announcements:
  - date: "2027-01-10"
    title: "Example"
    message: "Text."
    conditions:
      - folder: "{appdata}/sonarr"
      - any:
          - role: "plex"
          - file_match: "/srv/[a-z]+/.*\\.yml"
      - variable: "sonarr-4k_paths_location"
```

Violation example:

```yaml
announcements:
  - date: "2027-01-10"
    title: "Example"
    message: "Text."
    conditions:
      - folder: "opt/sonarr"
```

## announcements-entry

Keep announcement entries complete

Each entry of announcements.yml has a nonblank date, title and message; the date is a real calendar date written YYYY-MM-DD, and no two entries share a date and title. Its keys are only date, title, message, migration and conditions: an unknown key or a merge key (<<) is reported, and the legacy required_folder and required_file, read only by sb-go, carry no value. migration.required true needs a migration.tag. The message is read as sb's announcement viewer reads it, with sb's own Markdown code (pulldown-cmark 0.13 and its extensions): each HTML block or inline HTML (ANN-E020) and each full or collapsed reference link or image to a label the message doesn't define (ANN-E021) is reported at the message, in sb's order and words. Each problem names the entry (number, date, title) and ends with the contract's code: ANN-E001 to ANN-E004, ANN-E010, ANN-E020, ANN-E021 or ANN-E030. Not checked here: whether migration.tag is one of the repository's tags (ANN-E031), which sb announcements check reports from the tags cache.

Source kinds: announcements. Scope: file. Automatic fix: false.

Expected example:

```yaml
announcements:
  - date: "2027-01-10"
    title: "Example"
    message: "Text."
    migration:
      required: true
      tag: "traefik"
```

Violation example:

```yaml
announcements:
  - date: "2027-02-30"
    title: "Example"
    message: "Text."
    required_folder: "/opt/example"
```

## announcements-file

Keep announcements.yml readable under the contract's YAML rules

announcements.yml at the root of Saltbox and Sandbox follows Saltbox's announcements contract version 1 (schema/announcements.v1.md), whose YAML rules are sb's own, fixed for version 1. It is one YAML document that libyaml 0.2.5 parses: UTF-8 text of at most 1 MiB, no collection as a mapping key, no duplicate keys anywhere, only the YAML types' tags, the non-specific ! and !unsafe, and !vault and !vault-encrypted on a scalar, and plain values YAML 1.1 can construct, so impossible dates, 0b_, << and = are quoted. It stays within sb's reader limits: at most 100,000 nodes copied through aliases, 23,000 levels of nesting, 255 levels of flow brackets, and no alias inside its own anchor. Its root is a mapping, announcements: a list of mappings, each text field a scalar, migration a mapping and migration.required a bool. schema: is absent, null or the plain integer 1. Each message ends with the contract's code, ANN-F001 to ANN-F005, ANN-F010 or ANN-F011, which SARIF also gives as the result property code. A file these rules refuse gets no entry or condition checks; an unsupported schema: stops only the condition checks. Known differences from sb, all from the YAML parser: most core tags on the wrong kind of node (x: !!str [a], x: !!map abc) are ANN-F001 where sb reports ANN-F004, and a few tagged or << keys and empty tagged values are read differently; lint/testdata/announcements/README.md lists them.

Source kinds: announcements. Scope: file. Automatic fix: false.

Expected example:

```yaml
schema: 1
announcements:
  - date: "2027-01-10"
    title: "Example"
    message: "Text."
```

Violation example:

```yaml
schema: 2
announcements: []
```

## announcements-role

Name only roles with readable metadata in announcement conditions

Each role a valid condition of Saltbox's or Sandbox's own announcements.yml names, by role or by a {role:<name>} path or pattern, has role metadata that is valid schema 1 on its own: roles/<role>/meta/saltbox_role.yml or roles_retired/<role>.yml. The first file found counts, whatever it holds, and a role folder without one is passed over: for Saltbox, its roles/ and resources/roles/, then roles_retired/; for Sandbox, its roles/, then Saltbox's roles/ and resources/roles/, then Sandbox's and Saltbox's roles_retired/. sb shows an entry whose role it can't read to everyone, so the entry is reported (ANN-C050), not hidden. Sandbox reads Saltbox's roles through --saltbox-root or SALTBOX_LINT_SALTBOX_ROOT; without them, a note says so and a role not in Sandbox's roles/ is not reported. A metadata file excluded from linting stops the lookup unjudged. The linter's double-quoting convention for metadata, and its checks that read other files, don't count here.

Source kinds: announcements. Scope: the repository's own announcements.yml and the role metadata it names. Automatic fix: false.

Expected example:

```yaml
announcements:
  - date: "2027-01-10"
    title: "Example"
    message: "Text."
    conditions:
      - role: "example"
```

Violation example:

```yaml
announcements:
  - date: "2027-01-10"
    title: "Example"
    message: "Text."
    conditions:
      - folder: "{role:missing}/config"
```

## ansible-source-header

Keep ordered role source headers

Role defaults, tasks, handlers and vars start with the standard ordered header and a document marker within 20 lines. Extra metadata and continuation comments are allowed. Complete unambiguous metadata can be reordered with its comments; incomplete headers remain manual.

Source kinds: defaults, handlers, tasks, vars. Scope: file. Automatic fix: true.

Expected example:

```yaml
####################
# Title: Example
# Author(s): someone
# URL: https://example.com
# GNU General Public License v3.0
---
[]
```

Violation example:

```yaml
[]
```

## ansible-static-import

Use dynamic Ansible includes

Static task and role imports are rejected on actual tasks, with the corresponding include alternative. This semantic change is not an automatic fix.

Source kinds: handlers, playbook, tasks. Scope: file. Automatic fix: false.

Expected example:

```yaml
- include_tasks: example.yml
```

Violation example:

```yaml
- import_tasks: example.yml
```

## ansible-tag-name

Use literal kebab-case Ansible tags

Actual task, play, role and include-apply tags must be literal lowercase kebab-case strings. Quote string spellings of YAML typed values.

Source kinds: handlers, playbook, tasks. Scope: file. Automatic fix: false.

Expected example:

```yaml
- debug: {msg: ok}
  tags: good-tag
```

Violation example:

```yaml
- debug: {msg: ok}
  tags: Bad_tag
```

## ansible-when-list

Split when conjunctions into block lists

Represent an unparenthesized top-level logical and in a structural when scalar or list item as separate block-list items. Preserve explicit groups as indivisible conditions, retain operand order, and group nontrivial individual conditions. Keep conjunctions beneath or, negation, comparisons, filters, calls and conditional results intact. Other condition fields and Jinja conditions are outside this convention.

Source kinds: handlers, playbook, tasks. Scope: structural when fields. Automatic fix: true.

Expected example:

```yaml
- name: Example
  ansible.builtin.debug: {msg: ok}
  when:
    - (value is defined)
    - value
```

Violation example:

```yaml
- name: Example
  ansible.builtin.debug: {msg: ok}
  when: (value is defined) and value
```

## ansible-when-parentheses

Group nontrivial when conditions

Enclose the complete when condition in parentheses unless it is a single variable read, including direct field/item access or a standalone lookup, query or q call. Operations outside a lookup still need grouping. Unparenthesized top-level conjunctions belong to ansible-when-list instead; complete explicit groups remain valid. Check each indivisible when list item on structural Ansible owners; preserve nested precedence. Other condition fields and Jinja conditions are outside this convention.

Source kinds: handlers, playbook, tasks. Scope: structural when fields. Automatic fix: true.

Expected example:

```yaml
- name: Example
  ansible.builtin.debug: {msg: ok}
  when:
    - lookup('role_var', '_metrics_enabled', role='traefik')
    - (value is defined)
```

Violation example:

```yaml
- name: Example
  ansible.builtin.debug: {msg: ok}
  when: value is defined
```

## cloudflare-auth-contract

Read normalized Cloudflare authentication

Runtime expressions use normalized Cloudflare authentication variables instead of raw account members. Literal text and unrelated object attributes are not global account reads.

Source kinds: defaults, generic, handlers, inventory, playbook, tasks, vars. Scope: file. Automatic fix: false.

Expected example:

```yaml
value: '{{ cloudflare_scoped_token }}'
```

Violation example:

```yaml
value: '{{ cloudflare.api }}'
```

## computed-default-documentation

Exclude computed defaults from inventory docs

Owner-local computed _lookup defaults carry one of the two supported documentation-exclusion directives on the immediately preceding physical line. Safe block declarations can receive a Skip docs comment without changing their YAML data.

Source kinds: defaults. Scope: file. Automatic fix: true.

Expected example:

```yaml
# Skip docs
example_role_secret_lookup: value
```

Violation example:

```yaml
example_role_secret_lookup: value
```

## defaults-sections

Keep canonical defaults sections ordered

Recognized defaults section banners are unique and follow their canonical relative order; optional and unknown sections do not create requirements.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
################################
# Basics
################################
################################
# Docker
################################
```

Violation example:

```yaml
################################
# Docker
################################
################################
# Basics
################################
```

## docker-aggregate-contract

Compose Docker aggregates in override order

Read explicit role-local default before custom layers; preserve the supported network and host formulas, and keep custom environments solely in their final aggregate combine layer. Group conditional bases before combining the custom layer so it applies across every branch.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_docker_ports_default: [80]
example_role_docker_ports_custom: []
example_role_docker_ports: "{{ lookup('role_var', '_docker_ports_default', role='example') + lookup('role_var', '_docker_ports_custom', role='example') }}"
```

Violation example:

```yaml
example_role_docker_networks: []
```

## docker-empty-layers

Omit redundant empty Docker layers

Standalone empty Docker ports declarations and their unused Ports sections are omitted. Matching empty default/custom lists or maps need a meaningful additional aggregate source; network layers are exempt. Removing declarations requires a deliberate semantic change.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_docker_ports_default: [80]
example_role_docker_ports_custom: []
```

Violation example:

```yaml
example_role_docker_ports_default: []
example_role_docker_ports_custom: []
```

## docker-healthcheck-mode

Allow shell healthchecks explicitly

CMD-SHELL needs the exact cmd-shell allowance on its test key. The allowance affects only shell mode and cannot suppress shape or Jinja diagnostics.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_docker_healthcheck:
  test: # saltbox-lint allow cmd-shell
    - CMD-SHELL
    - curl --fail || exit 1
```

Violation example:

```yaml
example_role_docker_healthcheck:
  test:
    - CMD-SHELL
    - curl --fail || exit 1
```

## docker-healthcheck-shape

Use explicit Docker healthcheck block lists

Healthchecks declare exactly one test block list: NONE alone, CMD plus a nonempty executable and optional scalar argv, or CMD-SHELL plus one nonempty scalar command. Numeric and boolean values follow Ansible string normalization; null and collections are invalid. Otherwise valid flow lists with preservable scalar spellings and comments can be converted.

Source kinds: defaults. Scope: file. Automatic fix: true.

Expected example:

```yaml
example_role_docker_healthcheck:
  test:
    - CMD
    - curl
```

Violation example:

```yaml
example_role_docker_healthcheck:
  test: [CMD, curl]
```

## docker-helper-arguments

Pass public Docker lifecycle helper arguments

Docker lifecycle include vars use optional var_prefix, never the private _var_prefix fact.

Source kinds: handlers, playbook, tasks. Scope: file. Automatic fix: false.

Expected example:

```yaml
- include_tasks: /docker/create_docker_container.yml
  vars: {var_prefix: example}
```

Violation example:

```yaml
- include_tasks: /docker/create_docker_container.yml
  vars: {_var_prefix: example}
```

## docker-image-contract

Compose Docker images from role defaults

A role Docker image declaration has repository and tag companion defaults and reads both through explicit owner-targeted role_var lookups.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_docker_image_repo: example/app
example_role_docker_image_tag: latest
example_role_docker_image: "{{ lookup('role_var', '_docker_image_repo', role='example') }}:{{ lookup('role_var', '_docker_image_tag', role='example') }}"
```

Violation example:

```yaml
example_role_docker_image: example/app:latest
```

## docker-vars-policy

Keep shared Docker suffix policies consistent

Actual docker_vars lookup specs share one policy across Docker resources. Only literal omit:true declarations permit sparse fallback accesses, including implicit Ansible conditions. Invalid required sibling context is reported on the selected dependent source.

Source kinds: tasks. Scope: shared Docker resources. Automatic fix: false.

Expected example:

```yaml
- debug: {msg: ok}
```

Violation example:

```yaml
- debug: {msg: '{{ _docker_vars._docker_memory | default(0) }}'}
```

## git-clone-resource

Keep Git actions in the shared clone resource

Only the exact canonical Saltbox clone resource may invoke Git. Task and handler lists, nested blocks and action forms share this policy.

Source kinds: handlers, playbook, tasks. Scope: project identity. Automatic fix: false.

Expected example:

```yaml
- include_tasks: /resources/tasks/git/clone_git_repo.yml
```

Violation example:

```yaml
- git: {repo: example}
```

## include-loop-var

Name the loop variable of include loops

A loop or with_ lookup on include_tasks, include_role, import_tasks or import_role sets loop_control.loop_var to a literal name other than item. Included tasks may loop again, and their default item would overwrite the outer value. Loops on other modules cannot nest and are not checked. Renaming item in the included files is a semantic change with no automatic fix.

Source kinds: handlers, playbook, tasks. Scope: file. Automatic fix: false.

Expected example:

```yaml
- include_tasks: instance.yml
  loop: "{{ example_instances }}"
  loop_control:
    loop_var: instance
```

Violation example:

```yaml
- include_tasks: instance.yml
  loop: "{{ example_instances }}"
```

## jinja-conditional-length

Wrap long inline conditionals

A wholly inline Jinja conditional, including one without else, must not occupy a source line longer than 160 Unicode characters.

Source kinds: defaults, generic, handlers, inventory, playbook, tasks, vars. Scope: file. Automatic fix: true.

Expected example:

```yaml
v: "{{ a if enabled else b }}"
```

Violation example:

```yaml
v: "{{ 'this deliberately long value makes the complete physical source line exceed the conditional length limit' if a_long_condition_name_that_keeps_the_expression_inline else another_long_fallback_value }}"
```

## jinja-layout

Align multiline Jinja expressions

Align operators, conditional branches, call arguments and dictionary keys with their structural owner. Keep non-block closing braces beside the final token.

Source kinds: defaults, generic, handlers, inventory, playbook, tasks, vars. Scope: file. Automatic fix: true.

Expected example:

```yaml
v: "{{ a
       | f }}"
```

Violation example:

```yaml
v: "{{ a
 | f }}"
```

## jinja-redundant-conditional-parentheses

Omit standalone conditional result wrappers

A standalone Jinja output conditional with if and else does not need an enclosing result pair. Preserve groups used by operators, filters, calls, tuples and nested branches. This does not impose grouping on the condition.

Source kinds: defaults, generic, handlers, inventory, playbook, tasks, vars. Scope: standalone YAML Jinja outputs. Automatic fix: true.

Expected example:

```yaml
value: "{{ a if condition else b }}"
```

Violation example:

```yaml
value: "{{ (a if condition else b) }}"
```

## lint-directive

Keep lint allowances exact and local

Use # saltbox-lint allow cmd-shell on a Docker healthcheck test key that needs shell execution, or # saltbox-lint ignore RULE_ID after YAML code on the primary finding line. An inline ignore suppresses only the named rule on that physical line, or on every line of a multi-line flow scalar or flow collection it directly follows, never YAML syntax or lint-directive validation. Unknown, malformed and misplaced directives fail, as do ignores that suppress no finding; unnecessary cmd-shell allowances fail. Quoted and block scalar contents are not comments.

Source kinds: announcements, defaults, generic, handlers, inventory, playbook, retired-role, role-metadata, tasks, vars. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_docker_healthcheck:
  test: # saltbox-lint allow cmd-shell
    - CMD-SHELL
    - curl --fail || exit 1
```

Violation example:

```yaml
# saltbox-lint allow cmd-shell
example_role_enabled: true
```

## lookup-conditional-argument

Resolve conditionals before lookup calls

Lookup arguments must not contain unquoted conditional expressions, including forms without else. Choose between lookups outside the calls or pass an already resolved value.

Source kinds: defaults, generic, handlers, inventory, playbook, tasks, vars. Scope: file. Automatic fix: false.

Expected example:

```yaml
v: "{{ lookup('a') if enabled else lookup('b') }}"
```

Violation example:

```yaml
v: "{{ lookup('a', default=x if enabled else y) }}"
```

## network-health-contract

Pass explicit network health inputs

Network health includes pass source and target in their own vars; the shared resource cannot read caller-local Docker facts.

Source kinds: handlers, playbook, tasks. Scope: file. Automatic fix: false.

Expected example:

```yaml
- include_tasks: network_container_health_status.yml
  vars: {network_container_source: example, network_container_target: gluetun}
```

Violation example:

```yaml
- include_tasks: network_container_health_status.yml
```

## paths-role-var

Keep Paths defaults as direct references

The canonical Paths section of role defaults uses direct references rather than literal role_var or qualified .role_var lookups through lookup, query or q, with one exception: a derived path may read the role's own per-instance location as lookup('role_var', '_paths_location', role='example') in example's defaults, the role being the defaults file's own. role_var resolves that location through example_paths_location, then example_role_paths_location, so the role's location and folder (example_role_paths_location, example_role_paths_folder, example_paths_location and example_paths_folder) can't read it, directly or through an alias in them to an anchored value that holds the call, which is reported at the alias. The call has exactly those three arguments, the plugin and suffix positional and role by keyword, each a plain string literal; quote style and spacing are free. Another role or suffix, a missing role, query or q, a collection name, default=, instance= or a computed argument is still refused. Nested values are included; scope ends at the next real section banner or YAML document boundary. Calls elsewhere, unsafe/literal content and locally bound callees are outside this policy. Apart from that alias case, physical calls are checked without resolving aliases or variable values. Path sets derive from the instance name; semantic rewrites have no automatic fix.

Source kinds: defaults. Scope: canonical Paths section. Automatic fix: false.

Expected example:

```yaml
################################
# Paths
################################

example_role_paths_folder: "{{ example_name }}"
example_role_paths_location: "{{ server_appdata_path }}/{{ example_role_paths_folder }}"
example_role_paths_config_location: "{{ lookup('role_var', '_paths_location', role='example') }}/config"
```

Violation example:

```yaml
################################
# Paths
################################

example_role_paths_location: "{{ lookup('role_var', '_paths_folder', role='example') }}"
```

## role-directory-name

Use snake_case role directories

Role directories under roles and resources/roles use lowercase snake_case names; each selected source reports its own invalid owner.

Source kinds: defaults, generic, handlers, role-metadata, tasks, vars. Scope: file path. Automatic fix: false.

Expected example:

```yaml
# roles/good_role/tasks/main.yml
[]
```

Violation example:

```yaml
# roles/bad-role/tasks/main.yml
[]
```

## role-docker-state

Keep container state in the shared helper

Role defaults do not declare _role_docker_state because shared Docker lifecycle helpers own container state.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_enabled: true
```

Violation example:

```yaml
example_role_docker_state: started
```

## role-instance-loop

Loop over instances in the standard form

In a multi-instance role with metadata, an include_tasks or include_role that loops over <role>_instances uses loop: or with_items: over exactly "{{ <role>_instances }}", and its vars set only <role>_name, to the loop variable. Every instance then runs with the same variables, and other values belong to the metadata, defaults or inventory. Restructuring a loop is a semantic change with no automatic fix.

Source kinds: tasks. Scope: the owning role's metadata. Automatic fix: false.

Expected example:

```yaml
- ansible.builtin.include_tasks: main2.yml
  vars:
    example_name: "{{ instance }}"
  with_items: "{{ example_instances }}"
  loop_control:
    loop_var: instance
```

Violation example:

```yaml
- ansible.builtin.include_tasks: main2.yml
  vars:
    example_name: "{{ instance }}"
    example_port: 8080
  with_items: "{{ example_instances }}"
  loop_control:
    loop_var: instance
```

## role-lookup-target

Target role-aware lookups explicitly

Every live role_var and role_web lookup in defaults specifies role=, including legitimate cross-role reads.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_value: "{{ lookup('role_var', '_value', role='other') }}"
```

Violation example:

```yaml
example_role_value: "{{ lookup('role_var', '_value') }}"
```

## role-metadata-owned-keys

Leave metadata-owned variables to the metadata

A role's meta/saltbox_role.yml defines its instance variable (_instances or _name), and its _role_paths_folder and _role_paths_location; its renamed_from old names are retired. No defaults, vars or inventory file defines any of them. User overrides in localhost.yml and host_vars/localhost are exempt. Derived variables built from them, and the keys a role passes to the roles it includes, stay in defaults. Removing a definition changes behaviour and has no automatic fix.

Source kinds: defaults, inventory, vars. Scope: project role metadata and variable declarations. Automatic fix: false.

Expected example:

```yaml
example_role_paths_folders_list:
  - "{{ example_role_paths_location }}"
```

Violation example:

```yaml
# roles/example/meta/saltbox_role.yml declares paths
example_role_paths_location: "{{ server_appdata_path }}/example"
```

## role-metadata-required

Give every role with instances or paths its metadata

Once a project has role metadata, any roles/<role>/meta/saltbox_role.yml or roles_retired/<role>.yml of its own, each role that loops over <role>_instances in its tasks, or reads <role>_name or a <role>_role_paths_ variable directly or through a role_var lookup, in its defaults, tasks, handlers, vars or templates, has its own meta/saltbox_role.yml. A project without metadata, such as Sandbox before its migration while it reads a migrated Saltbox, gets no findings. The finding is at the role's first such use, in path and then source order, so each role is reported once, wherever it is checked from. A role listed under nonstandard_roles in .saltbox-lint, with the reason it has no metadata, is exempt; an entry that exempts nothing, because the project has metadata and the role is missing, has its file or uses nothing that needs one, is reported in .saltbox-lint when the whole project is checked, unless one of the role's files has a YAML or template syntax error that keeps its uses from being read. Retired roles' files need nothing; roles_retired/<role>.yml doesn't stand in for a live role's file. Writing metadata is a semantic change with no automatic fix.

Source kinds: defaults, handlers, tasks, template, vars. Scope: the role's defaults, tasks, handlers, vars and templates, the project's role metadata and nonstandard_roles. Automatic fix: false.

Expected example:

```yaml
# roles/example/meta/saltbox_role.yml declares the role's paths
example_role_paths_config: "{{ example_role_paths_location }}/config"
```

Violation example:

```yaml
# no roles/example/meta/saltbox_role.yml, while other roles have metadata
example_role_paths_config: "{{ example_role_paths_location }}/config"
```

## role-metadata-schema

Keep role metadata valid

roles/<role>/meta/saltbox_role.yml and roles_retired/<role>.yml declare a supported schema: version and match that version's JSON Schema, read from Saltbox's schema folder (Sandbox reads it from the Saltbox checkout). The file is one YAML document, as sb reads it. Strings are double-quoted and schema is a plain integer, without anchors, aliases or tags. Placeholders follow the per-field rules of the semantics page. A folder is relative and uses only {name}; a location starts with {appdata}/ and may use {name}, and {folder} when the same paths declares a folder. paths has both folder and location, or only shared_with, which names a single-instance role with its own paths. Removed forms, such as sidecars, {parent.*} placeholders and renamed_from's instance:, are reported with a hint. renamed_from keys start with the role's prefix and are owned or defined in its defaults. An old name appears once across all live roles' renamed_from, Saltbox's and Sandbox's together, and is never a variable in use: one that any role's metadata owns, the listing role's own included, or a renamed_from key; role-metadata-owned-keys reports a file that defines one. A message about Saltbox's metadata names its file, which is outside the project. retired: appears only, and always, in roles_retired.

Source kinds: retired-role, role-metadata. Scope: role metadata, its schema and the roles it names. Automatic fix: false.

Expected example:

```yaml
schema: 1
instances:
  multi: ["example"]
paths:
  folder: "{name}"
  location: "{appdata}/{folder}"
```

Violation example:

```yaml
schema: 1
instances:
  multi: [example]
paths:
  location: "/opt/{folder}"
```

## role-mount-appdata

Mount appdata through the role's paths

In a role with metadata, a container volume or mount source, in the role's docker volume and mount defaults or in a docker_container task, never reaches server_appdata_path except through a *_paths_location variable. The source is followed through the role's own defaults and role_var lookups until it reaches a *_paths_location variable or server_appdata_path; sources through other roles' variables are not judged. Shared mounts are listed under mount_appdata in the root .saltbox-lint file, each with a source, compared exactly except for spaces inside {{ }}, a reason, and optionally the roles it is limited to. An entry no mount matches is reported in .saltbox-lint when the whole project is checked without --include-analysis, as CI does, unless a role with metadata that it applies to has defaults, tasks or metadata the rule can't read, which may hold the mount. Changing a mount source moves data and has no automatic fix.

Source kinds: defaults, tasks. Scope: the owning role's defaults and metadata, and .saltbox-lint. Automatic fix: false.

Expected example:

```yaml
example_role_docker_volumes_default:
  - "{{ lookup('role_var', '_paths_location', role='example') }}:/config"
```

Violation example:

```yaml
example_role_docker_volumes_default:
  - "{{ server_appdata_path }}/example:/config"
```

## role-paths-not-in-tasks

Leave metadata-owned variables to the metadata

A role's tasks and handlers never set, through task vars or set_fact, a variable the role's metadata defines: its name or instances, or its paths. Keys passed to an included role are that role's own and are not judged here. Nor does any task set server_appdata_path. The one exception is the instance loop, whose vars set <role>_name to each instance; role-instance-loop checks that loop. Moving a value into metadata is a semantic change with no automatic fix.

Source kinds: handlers, tasks. Scope: the owning role's metadata. Automatic fix: false.

Expected example:

```yaml
- ansible.builtin.include_tasks: main2.yml
  vars:
    example_name: "{{ instance }}"
  with_items: "{{ example_instances }}"
  loop_control:
    loop_var: instance
```

Violation example:

```yaml
- ansible.builtin.set_fact:
    example_role_paths_location: /opt/example
```

## role-renamed-reference

Use renamed variables by their new names

Old names listed in a role's renamed_from are retired. No Jinja expression, template included, reads one; no task vars or set_fact sets one; and no role_var lookup reaches one, either as its role-level name or as the per-instance key of the role's own name or a declared instance. An old name that role_var still reads as a per-instance key is not a rename and does not belong in renamed_from. Renaming a use is a semantic change with no automatic fix.

Source kinds: defaults, generic, handlers, inventory, playbook, tasks, template, vars. Scope: project role metadata and every role-visible source. Automatic fix: false.

Expected example:

```yaml
- debug:
    msg: "{{ example_role_paths_location }}"
```

Violation example:

```yaml
- debug:
    msg: "{{ example_path }}"
```

## role-var-empty-default

Use role_var empty-value defaults

A repeated role_var conditional fallback uses the lookup's default= argument with default_if_empty=true instead of reading the same value twice.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_value: "{{ lookup('role_var', '_value', role='example', default=omit, default_if_empty=true) }}"
```

Violation example:

```yaml
example_role_value: "{{ lookup('role_var', '_value', role='example') if (lookup('role_var', '_value', role='example') | length > 0) else omit }}"
```

## role-variable-prefix

Use the owning role variable prefix

Top-level role defaults containing _role_ use their exact owning role prefix. All top-level defaults also avoid another locally established role's instance and role-default namespaces. Names matching their owning role are allowed to overlap companion prefixes unless a supported explicit role_var read captures the variable; variable-duplicate separately checks declaration clashes. Valid local defaults declarations, or a role's meta/saltbox_role.yml, establish an owner; tasks, handlers and vars alone do not. Missing, empty or malformed defaults do not claim a namespace. Directional namespace_sharing in the root .saltbox-lint file permits listed foreign namespaces for the declaring role without suppressing duplicate declarations. Explicit cross-role reads and inventory overrides remain valid. Namespace renames require a deliberate semantic change.

Source kinds: defaults. Scope: role defaults and local namespace owners. Automatic fix: false.

Expected example:

```yaml
example_name: example
example_role_enabled: true
```

Violation example:

```yaml
other_role_enabled: true
```

## role-web-contract

Use canonical role endpoint defaults

Complete subdomain/domain endpoint families derive host and URL defaults through role_web, with supported schemes and the HTTPS host fallback; direct string composition of matching subdomain and domain lookups uses the same policy.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_web_subdomain: example
example_role_web_domain: example.com
example_role_web_url: "{{ lookup('role_web', role='example', scheme='https') }}"
```

Violation example:

```yaml
example_role_web_subdomain: example
example_role_web_domain: example.com
example_role_web_url: "https://example.com"
```

## section-spacing

Separate section banners from variables

Named three-line section banners need at least one blank line before their variables. Canonical and custom titles share this spacing policy; empty sections and literal scalar contents are ignored. Fixes preserve existing spacing and variable documentation comments.

Source kinds: defaults, generic, inventory, vars. Scope: file. Automatic fix: true.

Expected example:

```yaml
################################
# Settings
################################

value: true
```

Violation example:

```yaml
################################
# Settings
################################
value: true
```

## svm-github-api-resource

Keep SVM access in the GitHub fallback resource

Only the exact canonical Saltbox GitHub API resource may read global svm; lexical bindings, attribute names and literal text are not reads.

Source kinds: defaults, generic, handlers, inventory, playbook, tasks, vars. Scope: project identity. Automatic fix: false.

Expected example:

```yaml
value: '{{ github_api_result }}'
```

Violation example:

```yaml
value: '{{ svm }}'
```

## template-partial-coverage

Explain unsupported static template coverage

Unsupported configuration, extension statements, expression grammar and scanner bounds receive an explicit partial-coverage warning. Supported checks do not validate runtime values, load imports or render output. Templates never receive fixes.

Source kinds: template. Scope: explicit template. Automatic fix: false.

Expected example:

```yaml
{{ value }}
```

Violation example:

```yaml
{% custom_extension value %}
```

## template-syntax

Check supported template delimiters and blocks

Explicit templates receive bounded, read-only delimiter and block checks. Literal text, quoted delimiters, comments and raw content are preserved. Unsupported expression or statement grammar is partial coverage, never a fabricated syntax error. No layout or style policy applies.

Source kinds: template. Scope: explicit template. Automatic fix: false.

Expected example:

```yaml
{% if enabled %}{{ value }}{% endif %}
```

Violation example:

```yaml
{% if enabled %}{{ value }}
```

## traefik-adapter-contract

Forward namespaced Traefik contracts in role includes

Matching include_role vars forward each namespaced Traefik suffix through an owner-targeted role_var call; the owning defaults declare the same contract. Context and forwarding diagnostics stay on their owning selected source.

Source kinds: defaults, handlers, tasks. Scope: role defaults and includes. Automatic fix: false.

Expected example:

```yaml
# roles/example/defaults/main.yml
example_role_nginx_web_subdomain: "nginx"
example_role_nginx_traefik_sso_middleware: "{{ traefik_default_sso_middleware }}"
example_role_nginx_traefik_middleware_default: "{{ traefik_default_middleware }}"
example_role_nginx_traefik_middleware_custom: ""
example_role_nginx_traefik_middleware_default_api: "{{ traefik_default_middleware_api }}"
example_role_nginx_traefik_middleware_custom_api: ""
example_role_nginx_traefik_certresolver: "{{ traefik_default_certresolver }}"
example_role_nginx_traefik_enabled: true
example_role_nginx_traefik_api_enabled: false
example_role_nginx_traefik_api_endpoint: ""

---
# roles/example/tasks/main.yml
- name: Execute nginx role
  ansible.builtin.include_role:
    name: nginx
  vars:
    nginx_role_web_subdomain: "{{ lookup('role_var', '_nginx_web_subdomain', role='example') }}"
    nginx_role_traefik_sso_middleware: "{{ lookup('role_var', '_nginx_traefik_sso_middleware', role='example') }}"
    nginx_role_traefik_middleware_default: "{{ lookup('role_var', '_nginx_traefik_middleware_default', role='example') }}"
    nginx_role_traefik_middleware_custom: "{{ lookup('role_var', '_nginx_traefik_middleware_custom', role='example') }}"
    nginx_role_traefik_middleware_default_api: "{{ lookup('role_var', '_nginx_traefik_middleware_default_api', role='example') }}"
    nginx_role_traefik_middleware_custom_api: "{{ lookup('role_var', '_nginx_traefik_middleware_custom_api', role='example') }}"
    nginx_role_traefik_certresolver: "{{ lookup('role_var', '_nginx_traefik_certresolver', role='example') }}"
    nginx_role_traefik_enabled: "{{ lookup('role_var', '_nginx_traefik_enabled', role='example') }}"
    nginx_role_traefik_api_enabled: "{{ lookup('role_var', '_nginx_traefik_api_enabled', role='example') }}"
    nginx_role_traefik_api_endpoint: "{{ lookup('role_var', '_nginx_traefik_api_endpoint', role='example') }}"
```

Violation example:

```yaml
- include_role: {name: nginx}
  vars:
    nginx_role_web_subdomain: "{{ lookup('role_var', '_nginx_web_subdomain', role='example') }}"
```

## traefik-api-contract

Declare the complete Traefik API contract

Traefik-enabled declarations require the API middleware default/custom pair in order, API enablement and endpoint defaults. Legacy middleware declarations are unsupported even without enablement. Direct and namespaced API endpoint defaults must be empty strings or valid literal Traefik v3 HTTP rules. Runtime templates and unresolved aliases are not evaluated.

Source kinds: defaults. Scope: file. Automatic fix: false.

Expected example:

```yaml
example_role_traefik_middleware_default_api: "{{ traefik_default_middleware_api }}"
example_role_traefik_middleware_custom_api: ""
example_role_traefik_enabled: false
example_role_traefik_api_enabled: false
example_role_traefik_api_endpoint: "PathPrefix(`/api`)"
```

Violation example:

```yaml
example_role_traefik_enabled: false
example_role_traefik_api_endpoint: "/api"
```

## traefik-renderer-contract

Consume the API contract in Traefik renderers

Roles declaring Traefik use the shared Docker renderer or consume API middleware, enablement and endpoint in actual copy content or referenced templates. Actual retirement fail paths are exempt; comments and debug text do not establish rendering.

Source kinds: defaults, handlers, tasks, template. Scope: role defaults, tasks and explicitly selected referenced templates. Automatic fix: false.

Expected example:

```yaml
# roles/example/defaults/main.yml
example_role_traefik_middleware_default_api: "{{ traefik_default_middleware_api }}"
example_role_traefik_middleware_custom_api: ""
example_role_traefik_enabled: true
example_role_traefik_api_enabled: true
example_role_traefik_api_endpoint: "PathPrefix(`/api`)"

---
# roles/example/tasks/main.yml
- name: Render API router
  ansible.builtin.copy:
    dest: /traefik/router.yml
    mode: "0644"
    content: |
      http:
        routers:
      {% if example_role_traefik_api_enabled %}
          example-api:
            entrypoints:
              - "websecure"
            rule: "{{ example_role_traefik_api_endpoint }}"
            middlewares:
      {% for item in traefik_middleware_api.split(',') %}
              - {{ item.strip() | string | to_json }}
      {% endfor %}
            service: "example"
      {% endif %}
        services:
          example:
            loadBalancer:
              servers:
                - url: "http://127.0.0.1:8080"
```

Violation example:

```yaml
example_role_traefik_enabled: false
```

## variable-duplicate

Declare variables once

Variable names are unique across defaults, vars and inventory files, including declarations with identical values and repeated declarations in separate YAML documents. Task and handler variables, nested data keys, YAML merge directives and user localhost.yml and host_vars/localhost/ overrides are excluded. Aliases and merge values are not expanded into declarations. Inventory group and host identities are not variables. Duplicate declarations carry related source locations and have no automatic fix.

Source kinds: defaults, inventory, vars. Scope: project variable declarations. Automatic fix: false.

Expected example:

```yaml
example_role_enabled: true
```

Violation example:

```yaml
example_role_enabled: true
---
example_role_enabled: false
```
