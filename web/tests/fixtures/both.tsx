// Mounted only in the disposable A+B+device Vite assembly.
import { start } from '@/app/start'
import { deviceModule } from '@/features/device/module'
import { moduleA } from './a/module'
import { moduleB } from './b/module'

start([moduleA, moduleB, deviceModule])
