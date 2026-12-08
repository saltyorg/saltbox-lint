# Rule reference

Generated from the rule registry. Run `make rules-update` to refresh it.

This reference describes the current rule registry. Registry JSON and source explanations require v0.2.0 or newer.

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
- [role-metadata-schema](#role-metadata-schema)
- [role-mount-appdata](#role-mount-appdata)
- [role-paths-not-in-tasks](#role-paths-not-in-tasks)
- [role-renamed-reference](#role-renamed-reference)
- [role-sidecar-include](#role-sidecar-include)
- [role-sidecar-shape](#role-sidecar-shape)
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

Source kinds: defaults, generic, handlers, inventory, playbook, retired-role, role-metadata, tasks, vars. Scope: file. Automatic fix: false.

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

The canonical Paths section of role defaults uses direct references rather than literal role_var or qualified .role_var lookups through lookup, query or q. Nested values are included; scope ends at the next real section banner or YAML document boundary. Calls elsewhere, unsafe/literal content and locally bound callees are outside this policy. Physical calls are checked without resolving aliases or variable values. Path sets derive from the instance name; semantic rewrites have no automatic fix.

Source kinds: defaults. Scope: canonical Paths section. Automatic fix: false.

Expected example:

```yaml
################################
# Paths
################################

example_role_paths_folder: "{{ example_name }}"
example_role_paths_location: "{{ server_appdata_path }}/{{ example_role_paths_folder }}"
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

A role's meta/saltbox_role.yml defines its instance variable (_instances or _name), its _role_paths_folder and _role_paths_location, and each sidecar's name and path variables; its renamed_from old names are retired. No defaults, vars or inventory file defines any of them. User overrides in localhost.yml and host_vars/localhost are exempt. Derived variables built from them stay in defaults. Removing a definition changes behaviour and has no automatic fix.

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

## role-metadata-schema

Keep role metadata valid

roles/<role>/meta/saltbox_role.yml and roles_retired/<role>.yml declare a supported schema: version and match that version's JSON Schema, read from Saltbox's schema folder (Sandbox reads it from the Saltbox checkout). Strings are double-quoted and schema is a plain integer, without anchors, aliases or tags. Placeholders follow the per-field rules of the semantics page. shared_with names a single-instance role with its own paths, sidecar roles have metadata, renamed_from keys start with the role's prefix and are owned or defined in its defaults, and retired: appears only, and always, in roles_retired.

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

In a role with metadata, a container volume or mount source, in the role's docker volume and mount defaults or in a docker_container task, never reaches server_appdata_path except through a *_paths_location variable. The source is followed through the role's own defaults and role_var lookups until it reaches a *_paths_location variable or server_appdata_path; sources through other roles' variables are not judged. Shared mounts are listed under mount_appdata in the root .saltbox-lint file, each with a source, compared exactly except for spaces inside {{ }}, a reason, and optionally the roles it is limited to. An entry no mount matches is reported in .saltbox-lint when the whole project is checked without --include-analysis, as CI does. Changing a mount source moves data and has no automatic fix.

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

A role's tasks and handlers never set, through task vars or set_fact, a variable the role's metadata defines: its name or instances, its paths, or its sidecars' names and paths. Nor does any task set server_appdata_path. The one exception is the instance loop, whose vars set <role>_name to each instance; role-instance-loop checks that loop. Moving a value into metadata is a semantic change with no automatic fix.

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

Old names listed in a role's renamed_from are retired. No Jinja expression, template included, reads one; no task vars or set_fact sets one; and no role_var lookup reaches one as its role-level name. A per-instance key that is also an old name still works through role_var, so lookups that reach it as an instance alias are allowed. Renaming a use is a semantic change with no automatic fix.

Source kinds: defaults, generic, handlers, inventory, playbook, tasks, template, vars. Scope: project role metadata and every role-visible source. Automatic fix: false.

Expected example:

```yaml
- debug:
    msg: "{{ example_role_paths_location }}"
```

Violation example:

```yaml
- debug:
    msg: "{{ example_paths_location }}"
```

## role-sidecar-include

Include sidecar roles through declared sidecars

When a role with metadata includes another role and passes that role's name or instances, or its paths, its metadata declares a sidecar for the included role, and each passed key is one the sidecar defines. A sidecar with data: false has no paths, and one with shape: "existing" has only the folder and location it declares. Declaring a sidecar is a semantic change with no automatic fix.

Source kinds: tasks. Scope: the owning role's metadata and the included role's metadata. Automatic fix: false.

Expected example:

```yaml
- ansible.builtin.include_role:
    name: postgres
  vars:
    postgres_instances: ["{{ lookup('role_var', '_postgres_name', role='example') }}"]
    postgres_role_paths_location: "{{ lookup('role_var', '_postgres_paths_location', role='example') }}"
```

Violation example:

```yaml
- ansible.builtin.include_role:
    name: redis
  vars:
    redis_instances: ["example-redis"]
```

## role-sidecar-shape

Place new sidecars in the standard layout

A sidecar without shape: "existing" uses the standard layout: its folder is {parent.folder}/<id> and its location {parent.location}/<id>. Omit both to get them. Sidecars that kept a layout from before metadata declare shape: "existing" and their own folder or location. A sidecar with data: false has no paths. Moving a sidecar's data is a semantic change with no automatic fix.

Source kinds: role-metadata. Scope: the metadata file. Automatic fix: false.

Expected example:

```yaml
schema: 1
instances:
  single: "example"
paths:
  folder: "{name}"
sidecars:
  postgres: {}
```

Violation example:

```yaml
schema: 1
instances:
  single: "example"
paths:
  folder: "{name}"
sidecars:
  postgres:
    location: "{appdata}/{folder}/db"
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
