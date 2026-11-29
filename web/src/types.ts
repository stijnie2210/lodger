export interface EngineInfo {
  name: string
  scopeKind: string
  scope: string
  owners: boolean
  readOnly?: boolean
  import?: 'url' | 'image-server'
}

export type Reach = 'public' | 'private' | 'none'

export type Status =
  | 'queued'
  | 'starting'
  | 'running'
  | 'stopping'
  | 'deleting'
  | 'stopped'
  | 'failed'
  | 'unknown'
  | 'deleted'

export interface Image {
  id: string
  name: string
  description?: string
  user: string
  cpu: number
  memoryMB: number
  kind: 'vm' | 'container'
  usable: boolean
  problem?: string
  limits: Limits
  savedFrom?: string
  importedFrom?: string
  sizeMB?: number
  deletable?: boolean
}

export interface Limits {
  minCPU: number
  maxCPU: number
  minMemoryMB: number
  maxMemoryMB: number
  minDiskMB: number
  diskResizable: boolean
  diskNote?: string
}

export interface Size {
  id: string
  name: string
  cpu: number
  memoryMB: number
  diskMB?: number
  fits: boolean
}

export interface Network {
  id: string
  name: string
  reach: Reach
  freeIPs: number
  usable: boolean
  problem?: string
}

export interface SSHKey {
  id: string
  label: string
  source: string
  public: string
}

export interface Limit {
  used: number
  max: number
  unlimited: boolean
}

export interface Quota {
  cpu: Limit
  memoryMB: Limit
  vms: Limit
  diskMB: Limit
}

export interface Offer {
  images: Image[]
  sizes: Size[]
  networks: Network[]
  keys: SSHKey[] | null
  quota: Quota
}

export interface Address {
  ip: string
  version: number
  reach: Reach
  network: string
}

export interface Access {
  ready: boolean
  command?: string
  reach: Reach
  hint: string
}

export interface Stage {
  label: string
  at?: string
}

export interface Progress {
  stages: Stage[]
  current: number
  failed: boolean
}

export interface Machine {
  id: string
  name: string
  status: Status
  engineInfo: string
  cpu: number
  memoryMB: number
  diskMB?: number
  image: string
  imageId?: string
  user: string
  addresses: Address[] | null
  created: string
  owner: string
  mine: boolean
  access: Access
  progress: Progress
  problem?: string
  busy?: string
  disks: Disk[]
  restorePoints?: RestorePoint[]
  restorePointMB?: number
  restorePointsOff?: string
  restorePointsAllDisks?: boolean
}

export interface RestorePoint {
  id: string
  name: string
  created: string
}

export interface Disk {
  id: string
  name: string
  sizeMB: number
  root: boolean
  removable: boolean
  kept?: boolean
  device?: string
  note?: string
}

export interface Spec {
  name: string
  imageId: string
  sizeId: string
  networkId: string
  keyId: string
  cpu?: number
  memoryMB?: number
  diskGB?: number
}
