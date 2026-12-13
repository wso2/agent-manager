path "secret/data/amp/*" {
  capabilities = ["create", "read"]
}
path "secret/destroy/amp/*" {
  capabilities = ["update"]
}
path "secret/metadata/amp/*" {
  capabilities = ["delete"]
}
path "auth/token/lookup-self" {
  capabilities = ["read"]
}
path "auth/token/renew-self" {
  capabilities = ["update"]
}
path "sys/capabilities-self" {
  capabilities = ["update"]
}
