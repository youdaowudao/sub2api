import type { Role } from './api'

// Company permissions are cumulative. Personal account settings and platform
// administrator privileges are independent of the company's role.
const member = { manageCompany: false, manageAdministrators: false }
const admin = { ...member, manageCompany: true }
const owner = { ...admin, manageAdministrators: true }
const roles = { member, admin, owner }

export function enterprisePermissions(role?: Role) {
  return role ? roles[role] ?? member : member
}

export function canManageMember(role: Role | undefined, target: Role) {
  const permissions = enterprisePermissions(role)
  return target === 'member' ? permissions.manageCompany : target === 'admin' && permissions.manageAdministrators
}
