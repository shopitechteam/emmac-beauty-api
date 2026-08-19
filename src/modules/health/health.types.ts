export type ComponentStatus = 'ok' | 'degraded' | 'unavailable';

export interface HealthStatus {
  status: 'ok';
}

export interface ReadinessStatus {
  status: ComponentStatus;
  uptimeSeconds: number;
  version: string;
  services: {
    mongodb: ComponentStatus;
    redis: ComponentStatus;
  };
  timestamp: string;
}
